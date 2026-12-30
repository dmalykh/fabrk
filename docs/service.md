# Running fabrk as a service

`fabrk start` works in the background until the computer restarts. To start it again by itself, let launchd (macOS) or systemd (Linux) run `fabrk start --foreground`.

Both start it with an almost empty environment. So check two things:

- **`PATH`** must have everything that your commands and variables use, such as `gh`, `claude` and `jq`. `command -v gh claude jq` shows where they are.
- **Tokens** come from `secret.vars` or from a `command` in a [`variable`](configuration.md#variable), not from your terminal.

Stop a fabrk that already runs before you load the service: `fabrk stop`. Only one can work at a time.

## macOS: launchd

Save this as `~/Library/LaunchAgents/fabrk.plist`, and change `/Users/me`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>fabrk</string>
  <key>ProgramArguments</key>
  <array>
    <string>/opt/homebrew/bin/fabrk</string>
    <string>start</string>
    <string>--foreground</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>/Users/me/.local/bin:/opt/homebrew/bin:/usr/bin:/bin</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>/Users/me/.fabrk/launchd.log</string>
  <key>StandardErrorPath</key>
  <string>/Users/me/.fabrk/launchd.log</string>
</dict>
</plist>
```

```bash
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/fabrk.plist   # start, now and after every login
launchctl kickstart -k gui/$(id -u)/fabrk                             # restart, for example after an upgrade
launchctl bootout gui/$(id -u)/fabrk                                  # stop
```

It starts when you log in, not when the computer starts, because the keychain with your logins opens only then.

## Linux: systemd

Save this as `~/.config/systemd/user/fabrk.service`, and change the paths:

```ini
[Unit]
Description=fabrk

[Service]
ExecStart=/home/me/go/bin/fabrk start --foreground
Environment=PATH=/home/me/.local/bin:/home/me/go/bin:/usr/local/bin:/usr/bin:/bin
Restart=always
RestartSec=5
KillMode=process

[Install]
WantedBy=default.target
```

```bash
systemctl --user daemon-reload
systemctl --user enable --now fabrk   # start, now and after every login
loginctl enable-linger                # also without a login
systemctl --user restart fabrk        # for example after an upgrade
journalctl --user -u fabrk            # the log
```

`KillMode=process` matters: without it, systemd ends the running commands together with fabrk.

## What to know

- With `KeepAlive` or `Restart=always`, `fabrk stop` and `s` on the screen stop it only for a moment. Use the commands above.
- Commands that ran when the computer went off count as killed, and are tried again after the pause of `retry_pauses`.
- fabrk does not keep the computer awake. After sleep it goes on, and polls that are due run at once.
