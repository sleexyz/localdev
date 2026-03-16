service := "com.slee2.localdev"
plist := "~/Library/LaunchAgents/" + service + ".plist"
bin := "/Users/slee2/projects/localdev/localdev"

[group('build')]
build:
    go build -o {{bin}} main.go

[group('service')]
install: build
    cp launchd/{{service}}.plist {{plist}}
    launchctl bootout gui/$(id -u)/{{service}} 2>/dev/null || true
    launchctl bootstrap gui/$(id -u) {{plist}}
    @echo "Installed and started. Check: just status"

[group('service')]
reinstall: build
    cp launchd/{{service}}.plist {{plist}}
    launchctl bootout gui/$(id -u)/{{service}} 2>/dev/null || true
    launchctl bootstrap gui/$(id -u) {{plist}}
    @echo "Reinstalled and started. Check: just status"

[group('service')]
uninstall:
    launchctl bootout gui/$(id -u)/{{service}} 2>/dev/null || true
    rm -f {{plist}}
    @echo "Service uninstalled. Logs remain at ~/Library/Logs/localdev*.log"

[group('service')]
start:
    launchctl bootstrap gui/$(id -u) {{plist}}

[group('service')]
stop:
    launchctl bootout gui/$(id -u)/{{service}}

[group('service')]
restart:
    launchctl kickstart -k gui/$(id -u)/{{service}}

[group('service')]
status:
    @launchctl print gui/$(id -u)/{{service}} 2>/dev/null | head -20 || echo "Service not loaded"

[group('service')]
logs:
    tail -f ~/Library/Logs/localdev.log ~/Library/Logs/localdev.error.log

[group('dev')]
run:
    NAME=d go run main.go
