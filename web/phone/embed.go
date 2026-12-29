package phone

import "embed"

// Files holds the phone UI assets (no tests).
//
//go:embed index.html style.css app.js logic.js icon.png
var Files embed.FS
