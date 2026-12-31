//go:build !release

// Package webui serves the embedded web UI. Builds without the "release" tag
// carry a small placeholder page so the Go API, CLI and tests work without a
// prebuilt frontend bundle.
package webui

const stubIndex = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>rnd — UI not built</title>
<style>body{font-family:system-ui,sans-serif;background:#0f1115;color:#e6e8ee;display:grid;place-items:center;min-height:100vh;margin:0}main{max-width:600px;padding:32px;line-height:1.55}code{background:#1c2030;padding:2px 6px;border-radius:6px}pre{background:#161a26;padding:14px;border-radius:8px;overflow:auto}</style></head>
<body><main><h1>rnd API is running — UI bundle not built</h1>
<p>This binary was built without the embedded web UI. Build the frontend and rebuild with the <code>release</code> build tag:</p>
<pre>make build</pre>
<p>The JSON API under <code>/api/</code>, the CLI (<code>rnd search</code>, <code>rnd mcp</code>, …) and <code>rnd run</code> work normally in this build.</p>
<script nonce="__RND_NONCE__">/*__RND_BOOTSTRAP__*/</script></main></body></html>`

func Index() ([]byte, bool) {
	return []byte(stubIndex), true
}

func Asset(name string) ([]byte, string, bool) {
	return nil, "", false
}

func Built() bool { return false }
