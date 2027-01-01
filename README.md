# Stremio Remote

Control Stremio on a Windows PC from the browser on your phone. It is one small program for the PC, with nothing to install on the phone.

This is an unofficial project. It is not made, endorsed or supported by Stremio.

- **Playback:** play, pause, seek, volume, mute, fullscreen, previous and next
- **Search:** find a movie or series in every installed addon, then play it or its trailer
- **Episodes and streams:** pick them from a list, with streams grouped by addon
- **Audio and subtitles:** switch tracks
- **D-pad:** move around the Stremio window like with a TV remote
- **Open or restart Stremio** on the PC from the phone

| Playing | Navigate | Search |
|---|---|---|
| <img src="docs/playing.png" alt="Phone page with the playing title, seek bar, playback buttons and volume" width="250"> | <img src="docs/navigate.png" alt="Phone page with a d-pad, OK, Back and Home" width="250"> | <img src="docs/search.png" alt="Phone page with search results for movies and series" width="250"> |

## When it helps

- **Watching from the bed or sofa:** the PC is across the room, and you want to pause, turn the volume down or start the next episode without getting up.
- **A media PC in the living room:** the PC is connected to the TV, and your phone replaces the keyboard and mouse.
- **Watching with others:** everyone can pair their own phone, so anyone can pause or pick the next episode.
- **Wrong subtitles or audio:** switch tracks from your phone in the middle of a movie, without opening menus over the video.
- **Finding something to watch:** search with your phone's keyboard instead of typing on a PC across the room.

## Get started

1. Install it with winget, in a terminal:

   ```
   winget install alandsamuel.StremioRemote
   ```

   Or download `stremio-remote.exe` from the [latest release](https://github.com/alandsamuel/stremio-remote-access/releases/latest) and keep it in a folder of its own. Either way, the program is not signed, so Windows may warn about an unknown publisher.
2. If Stremio is running, exit it from its tray icon. Closing its window only hides it.
3. Start it: open a new terminal and run `stremio-remote`, or open the file you downloaded. It adds an icon to the system tray and opens Stremio.
4. If Windows Firewall asks, allow access on **private networks**.
5. Click the tray icon, choose **Open Stremio Remote** and scan the QR code with your phone. Or open the phone link shown under **Ports** and type the PIN.

A phone pairs once and stays paired. Each QR code and PIN works for one phone and expires after 5 minutes.

### Update or uninstall

Choose **Quit** in the tray menu first. Paired phones stay paired after an update.

| Installed with | Update | Uninstall |
|---|---|---|
| winget | `winget upgrade alandsamuel.StremioRemote` | Turn off **Start with Windows**, quit, then `winget uninstall alandsamuel.StremioRemote` |
| Download | Replace `stremio-remote.exe` | Turn off **Start with Windows**, quit, then delete the file |

Settings and paired phones stay in `%AppData%\stremio-remote`. Delete that folder to remove them too.

## Everyday use

**Open Stremio through Stremio Remote, not from its own icon.** Otherwise Stremio cannot be controlled. If that happens, choose **Restart Stremio** on the phone or the dashboard. This stops anything playing.

### Phone

| Tab | What it does |
|---|---|
| **Playing** | Controls the video, and lists its episodes, streams, audio and subtitles |
| **Navigate** | D-pad for the Stremio window. While a video is open, the arrows do what the arrow keys do in Stremio's player |
| **Search** | Finds something to play |

The light next to the title is green when Stremio responds, grey when the phone cannot reach the PC, and red when the PC answers but Stremio does not.

### Tray icon

Click it to open the dashboard, turn **Start with Windows** on or off, restart the remote or quit it. Quitting leaves Stremio open. If you don't see the icon, look behind the **^** arrow next to the clock.

### Dashboard

<http://127.0.0.1:8091>, on the PC only. It shows the player status, the pairing code, the ports and the paired phones with their address. You can open, restart or close Stremio and revoke phones here.

<img src="docs/dashboard.png" alt="Dashboard with the player status, QR code and PIN, ports and paired devices" width="600">

A MAC address only appears for phones on the same local network, and phones often use a random one.

### Start with Windows

Click the tray icon and choose **Start with Windows**. A check mark shows that it is on. At sign-in it then opens Stremio too. If you move `stremio-remote.exe`, choose it again.

If you made a shortcut in `shell:startup` for an earlier version, delete it.

## Away from home

Use a VPN such as [Tailscale](https://tailscale.com) on both the PC and the phone. Then open `http://<Tailscale address of the PC>:8090` on the phone and pair with the PIN. Do not forward port 8090 to the internet.

The browser treats this as a separate site, so the phone pairs once more and appears twice in the list.

## Use it with an AI agent

An AI agent that can send web requests to your PC can control Stremio too: search, play, pause, change episodes and so on. The [guide for AI agents](https://gist.github.com/alandsamuel/8a7db22654942f4f2cc587e9b89b27af) explains how. Give your agent this message, and replace `<PC address>` with the one shown under **Ports** on the dashboard:

> Read https://gist.github.com/alandsamuel/8a7db22654942f4f2cc587e9b89b27af and use it to control my Stremio at `http://<PC address>:8090`. Ask me for the PIN.

The agent pairs like a phone, appears in the device list, and can be revoked there. Agents that only run in the cloud cannot reach your PC.

## Settings

Settings are in `%AppData%\stremio-remote\config.json`. After changing them, choose **Restart** in the tray menu.

| Setting | Default |
|---|---|
| `phonePort` | `8090` |
| `dashboardPort` | `8091` |
| `stremioPath` | Stremio's normal install folder |

If the QR code leads to the wrong address, for example because of a VPN, set the address yourself:

```
stremio-remote.exe -host <PC address>
```

## Problems

| Problem | Solution |
|---|---|
| Phone says the PC is not reachable | Check that the tray icon is there, that the phone is on the same network, and that the firewall allows private networks |
| Phone says Stremio is not reachable | Tap **Open Stremio on the PC** |
| Stremio "was opened without remote control" | Tap **Restart Stremio** |
| The link stopped working after the PC got a new address | Choose **Restart** in the tray menu, then scan the QR code again |
| Something else | Look in `%AppData%\stremio-remote\remote.log` |

## Security

- Use it only on a network you trust. Traffic is plain HTTP, so someone on the same Wi-Fi could capture a phone's access token.
- A paired phone can control, open and restart Stremio. Revoke phones you no longer use; this takes effect at once.
- The dashboard and Stremio's debug port (9222) accept connections from this PC only. While Stremio is open this way, any program on the PC can control its page through the debug port.
- Only a hash of each phone's token is stored.

## Limits

- Made for Stremio 6.3.2 on Windows. A Stremio update can break search, episodes, streams, navigation or track selection until this program is adapted.
- The phone needs internet access to show posters. Posters from unknown hosts are left out, because such links can contain private keys.
- Stremio keeps one resume position per series, so returning to an earlier episode starts it from the beginning.

## Development

Needs Go 1.27 or later. The tests for the web pages also need Node.js.

```
go build -trimpath -ldflags "-s -w -H windowsgui" -o stremio-remote.exe ./cmd/stremio-remote

go vet ./...
go test ./...
node --test "internal/**/*.test.js" "web/**/*.test.mjs"
```

## Support 

https://saweria.co/goldiegaming | https://ko-fi.com/alandtiwa

## License

[MIT](LICENSE)
