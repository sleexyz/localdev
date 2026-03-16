package main

import (
	"context"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var codeServerPrefixes = []string{
	"_static", "proxy", "absproxy", "login", "logout", "update",
	"healthz", "vscode", "manifest.json", "robots.txt",
	".well-known", "mint-key", "api",
}

type Entry struct {
	Score string
	Path  string
	Name  string
}

var landingTmpl = template.Must(template.New("landing").Parse(`<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8">
<title>localdev</title>
<style>
  * { box-sizing: border-box; margin: 0; padding: 0; }
  body { font-family: system-ui, sans-serif; background: #1e1e1e; color: #ccc; height: 100vh; display: flex; flex-direction: column; align-items: center; padding-top: 15vh; }
  #filter { background: #2d2d2d; border: 1px solid #444; color: #fff; font-size: 1.2em; padding: 10px 16px; border-radius: 6px; width: 500px; outline: none; }
  #filter:focus { border-color: #569cd6; }
  #list { width: 500px; margin-top: 4px; }
  .entry { display: block; padding: 8px 16px; border-radius: 4px; text-decoration: none; color: #569cd6; cursor: pointer; }
  .entry.active { background: #094771; }
  .name { }
  .path { color: #666; font-size: 0.85em; margin-left: 8px; }
  .empty { color: #666; padding: 12px 16px; }
</style>
</head>
<body>
<input id="filter" type="text" placeholder="filter..." autofocus>
<div id="list"></div>
<script>
var entries = [
{{range .Entries}}  {name:{{.Name | js}}, path:{{.Path | js}}},
{{end}}];
var filtered = entries.slice();
var sel = 0;
var input = document.getElementById('filter');
var list = document.getElementById('list');

function render() {
  if (filtered.length === 0) {
    list.innerHTML = '<div class="empty">no matches</div>';
    return;
  }
  list.innerHTML = filtered.map(function(e, i) {
    var cls = i === sel ? 'entry active' : 'entry';
    return '<a class="' + cls + '" href="/?folder=' + encodeURIComponent(e.path) + '">' +
      '<span class="name">' + esc(e.name) + '</span>' +
      '<span class="path">' + esc(e.path) + '</span></a>';
  }).join('');
}

function esc(s) {
  var d = document.createElement('div');
  d.textContent = s;
  return d.innerHTML;
}

input.addEventListener('input', function() {
  var q = input.value.toLowerCase();
  filtered = entries.filter(function(e) {
    return e.name.toLowerCase().includes(q) || e.path.toLowerCase().includes(q);
  });
  sel = 0;
  render();
});

input.addEventListener('keydown', function(e) {
  if (e.key === 'ArrowDown') {
    e.preventDefault();
    if (sel < filtered.length - 1) sel++;
    render();
  } else if (e.key === 'ArrowUp') {
    e.preventDefault();
    if (sel > 0) sel--;
    render();
  } else if (e.key === 'Enter') {
    e.preventDefault();
    if (filtered.length > 0) {
      window.location.href = '/?folder=' + encodeURIComponent(filtered[sel].path);
    }
  }
});

render();
</script>
</body>
</html>
`))

func main() {
	port := flag.Int("port", 3445, "public-facing port")
	csPort := flag.Int("cs-port", 12345, "internal code-server port")
	flag.Parse()

	csAddr := fmt.Sprintf("127.0.0.1:%d", *csPort)
	csURL, _ := url.Parse("http://" + csAddr)

	cmd := startCodeServer(csAddr)
	defer func() {
		if cmd.Process != nil {
			cmd.Process.Signal(syscall.SIGTERM)
			cmd.Wait()
		}
	}()

	waitForReady("http://" + csAddr + "/healthz")
	log.Printf("code-server ready on %s", csAddr)

	proxy := httputil.NewSingleHostReverseProxy(csURL)

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path

		// Root path
		if path == "/" {
			// If there are query params (like ?folder=...), proxy to code-server
			if r.URL.RawQuery != "" {
				proxy.ServeHTTP(w, r)
				return
			}
			// Otherwise serve landing page
			serveLanding(w)
			return
		}

		// Known code-server paths → proxy
		if isCodeServerPath(path) {
			proxy.ServeHTTP(w, r)
			return
		}

		// Everything else → zoxide query → redirect
		trimmed := strings.Trim(path, "/")
		keywords := strings.Split(trimmed, "/")
		resolved, err := zoxideQuery(keywords...)
		if err != nil {
			http.Error(w, fmt.Sprintf("zoxide query failed: %v", err), http.StatusNotFound)
			return
		}
		http.Redirect(w, r, "/?folder="+url.QueryEscape(resolved), http.StatusFound)
	})

	srv := &http.Server{
		Addr:    fmt.Sprintf(":%d", *port),
		Handler: mux,
	}

	// Handle signals
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("listening on http://localhost:%d", *port)
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down...")
	srv.Shutdown(context.Background())
}

func startCodeServer(bindAddr string) *exec.Cmd {
	cmd := exec.Command("code-server", "--bind-addr", bindAddr, "--auth", "none")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		log.Fatalf("failed to start code-server: %v", err)
	}
	log.Printf("started code-server (pid %d) on %s", cmd.Process.Pid, bindAddr)
	return cmd
}

func waitForReady(url string) {
	client := &http.Client{Timeout: 1 * time.Second}
	for {
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func zoxideQuery(keywords ...string) (string, error) {
	args := append([]string{"query"}, keywords...)
	cmd := exec.Command("zoxide", args...)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func zoxideList() ([]Entry, error) {
	cmd := exec.Command("zoxide", "query", "--list", "--score")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		line = strings.TrimSpace(line)
		// Format: "  123.4 /path/to/dir"
		parts := strings.SplitN(line, " ", 2)
		if len(parts) != 2 {
			continue
		}
		score := strings.TrimSpace(parts[0])
		path := strings.TrimSpace(parts[1])
		// Validate score is numeric
		if _, err := strconv.ParseFloat(score, 64); err != nil {
			continue
		}
		name := path
		if idx := strings.LastIndex(path, "/"); idx >= 0 {
			name = path[idx+1:]
		}
		entries = append(entries, Entry{Score: score, Path: path, Name: name})
	}
	return entries, nil
}

func isCodeServerPath(path string) bool {
	// Strip leading slash and get first segment
	trimmed := strings.TrimPrefix(path, "/")
	seg := trimmed
	if idx := strings.Index(trimmed, "/"); idx >= 0 {
		seg = trimmed[:idx]
	}
	for _, prefix := range codeServerPrefixes {
		if seg == prefix {
			return true
		}
	}
	// code-server serves assets from /stable-<hash>/...
	if strings.HasPrefix(seg, "stable-") {
		return true
	}
	return false
}

func serveLanding(w http.ResponseWriter) {
	entries, err := zoxideList()
	if err != nil {
		entries = nil
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	landingTmpl.Execute(w, struct{ Entries []Entry }{entries})
}
