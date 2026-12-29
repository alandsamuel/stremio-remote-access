# Stremio Remote

Control Stremio on a Windows PC from a phone browser on the same network. One small Go program: no Node.js, no app to install on the phone.

- Play, pause, seek, volume, mute, fullscreen
- Previous, next and episode list, with streams from every installed addon
- Search every installed addon and play a movie, episode or trailer from the phone
- Navigate the Stremio window with a d-pad, like a TV remote
- Audio and subtitle selection
- Phones pair once with a QR code or PIN, and can be removed on the PC

## Download

Get `stremio-remote.exe` from the [latest release](https://github.com/alandsamuel/stremio-remote-access/releases/latest) and keep it in a folder of its own. It is not signed, so Windows may warn about an unknown publisher the first time.

## Build

Needs Go 1.27 or later.

```
go build -trimpath -ldflags "-s -w -H windowsgui" -o stremio-remote.exe ./cmd/stremio-remote
```

## Use

1. Exit Stremio from its tray icon (closing the window only hides it), then start `stremio-remote.exe`. It opens Stremio with remote control enabled.
2. Allow it on **private networks** if Windows Firewall asks.
3. On the PC, open <http://127.0.0.1:8091> and scan the QR code, or open the link on the phone and type the PIN.

Always open Stremio this way. If Stremio is closed or was opened normally, the phone and the dashboard show a button to open or restart it. If the remote is already running, starting it again only opens Stremio.

The remote runs as an icon in the system tray. Click it to open the dashboard, restart the remote or quit it; Stremio stays open. Windows may keep the icon behind the **^** arrow; drag it to the taskbar to always see it. Messages go to `%AppData%\stremio-remote\remote.log`.

### Start with Windows

Press Win+R, open `shell:startup` and put a shortcut to `stremio-remote.exe` there. At sign-in it also opens Stremio. Turn it off under Task Manager > Startup apps.

On the phone, **Playing** controls the video, **Navigate** is the d-pad and **Search** finds something to play. While a video is open, the d-pad arrows do what the arrow keys do in Stremio's player.

## Settings

`%AppData%\stremio-remote\config.json` holds the ports, the path to Stremio and the paired phones. After changing it, choose **Restart** in the tray menu.

If the link shows the wrong address, for example because of a VPN, set it yourself:

```
stremio-remote.exe -host 192.168.1.20
```

## Security

- Use it only on a network you trust. Traffic is plain HTTP, so someone on the same Wi-Fi could capture a phone's access token. Do not forward port 8090 to the internet.
- The dashboard (8091) and Stremio's debug port (9222) accept connections from this PC only. While Stremio is open this way, any program on this PC can control its page through the debug port.
- Only a hash of each phone's token is stored. Removing a phone takes effect at once.

## Limits

- Stremio updates its own interface. An update can break search, episodes, streams, navigation or track selection until this program is adapted.
- Posters come straight from public image hosts, so the phone needs internet access to show them. Posters from other hosts are left out, because such links can contain private keys.
- Stremio keeps one resume position per series, so returning to an earlier episode starts it from the beginning.

## Test

```
go vet ./...
go test ./...
node --test "internal/**/*.test.js" "web/**/*.test.mjs"
```
