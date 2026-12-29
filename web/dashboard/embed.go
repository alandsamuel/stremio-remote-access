package dashboard

import "embed"

// Files holds the PC dashboard static assets (no tests).
//
//go:embed index.html style.css app.js logic.js icon.png
var Files embed.FS
