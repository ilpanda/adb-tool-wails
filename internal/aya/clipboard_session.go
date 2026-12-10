package aya

import (
	"adb-tool-wails/internal/adb"
	"context"
	"time"
)

const ClipboardPocVersion = AyaDexVersion + "-clipboard-poc.1"

// WithClipboardSession runs one private shell process. Closing stdin also ends a probe
// that only requested the handshake. The device has an independent lifetime limit.
func WithClipboardSession(param adb.ExecuteParams, dex, version string, test func(*Client, map[string]interface{}) error) error {
	if param.Ctxt == nil {
		param.Ctxt = context.Background()
	}
	ctx, cancel := context.WithTimeout(param.Ctxt, 60*time.Second)
	defer cancel()
	param.Ctxt = ctx
	return withClipboardPipe(param, dex, version, test)
}

func withClipboardPipe(param adb.ExecuteParams, dex, version string, test func(*Client, map[string]interface{}) error) error {
	return withShellPipe(param, dex, version, shellSession{name: "clipboard", entryPoint: "ClipboardSession"}, test)
}
