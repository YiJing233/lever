//go:build darwin

package desktophelper

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const darwinPreviewErrPrefix = "LEVER_PREVIEW_ERR:"

// JXA sends a GURL AppleEvent directly to the default HTTPS browser so macOS
// preserves #fragment on file:// HTML preview URLs.
const darwinOpenBrowserJXA = `
ObjC.import('AppKit');
ObjC.import('Foundation');

function run(argv) {
  try {
    var target = argv[0];
    var ws = $.NSWorkspace.sharedWorkspace;
    var httpsURL = $.NSURL.URLWithString('https://example.invalid');
    var browserURL = ws.URLForApplicationToOpenURL(httpsURL);
    if (!browserURL || browserURL.isNil()) {
      return 'LEVER_PREVIEW_ERR:no default web browser configured';
    }
    var gurl = 0x4755524c; // 'GURL'
    var keyDirectObject = 0x2d2d2d2d; // '----'
    var ev = $.NSAppleEventDescriptor.appleEventWithEventClassEventIDTargetDescriptorReturnIDTransactionID(
      gurl, gurl, $(), -1, 0
    );
    ev.setParamDescriptorForKeyword(
      $.NSAppleEventDescriptor.descriptorWithString(target),
      keyDirectObject
    );
    var cfg = $.NSWorkspaceOpenConfiguration.configuration;
    cfg.setAppleEvent(ev);
    var done = false;
    var errMsg = '';
    ws.openApplicationAtURLConfigurationCompletionHandler(browserURL, cfg, function(app, err) {
      if (err && !err.isNil()) {
        errMsg = ObjC.unwrap(err.localizedDescription);
      }
      done = true;
    });
    var deadline = Date.now() + 8000;
    while (!done && Date.now() < deadline) {
      $.NSRunLoop.currentRunLoop.runUntilDate($.NSDate.dateWithTimeIntervalSinceNow(0.02));
    }
    if (!done) {
      return 'LEVER_PREVIEW_ERR:timed out waiting for default web browser';
    }
    if (errMsg) {
      return 'LEVER_PREVIEW_ERR:' + errMsg;
    }
    return 'OK';
  } catch (e) {
    return 'LEVER_PREVIEW_ERR:' + String(e);
  }
}
`

func openInSystemBrowser(fileURL string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", darwinOpenBrowserJXA, fileURL)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if detail, ok := strings.CutPrefix(out, darwinPreviewErrPrefix); ok {
		return fmt.Errorf("open preview in browser: %s", strings.TrimSpace(detail))
	}
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("open preview in browser: %w", ctx.Err())
		}
		// Prefer clean stderr lines without macOS TIS/keyboard layout noise.
		var kept []string
		for _, line := range strings.Split(stderr.String(), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.Contains(line, "TISFileInterrogator") {
				continue
			}
			kept = append(kept, line)
		}
		if len(kept) > 0 {
			return fmt.Errorf("open preview in browser: %s", strings.Join(kept, "; "))
		}
		return err
	}
	return nil
}
