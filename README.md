# forum-mcp

Read-only MCP server for phpBB 3.x forums (prosilver-derived styles). One static binary.

```
go install github.com/jaenster/forum-mcp@latest   # or: go build -o forum-mcp .
./forum-mcp add https://d2mods.info/forum/     # browse as a guest
./forum-mcp login https://d2mods.info/forum/   # or log in through your browser
./forum-mcp install                            # register with Claude Code / Claude Desktop
```

## Tools

`session`, `list_forums`, `list_topics`, `read_topic`, `search`. Every tool takes an optional
`site` (a registered board or any board URL). Results are TOON; post bodies follow as text blocks.

## Login

`login` serves the board on a loopback port and opens it in your default browser. You log in on
the board's own form; the proxy passes the request on, ticks "remember me" and keeps the session
cookies and your browser's headers. The password travels through the process but is never stored.

Afterwards the server navigates the way that browser does: the same headers in the same order,
over a connection with the matching TLS and HTTP/2 fingerprint (Firefox, Chromium-based and
Safari). Guests use a plain client with an honest `forum-mcp` user agent.

Limits: password managers do not autofill on `127.0.0.1`, and captchas bound to the board's
domain (reCAPTCHA, Turnstile, a Cloudflare challenge) cannot be solved through the proxy.

Boards whose bot check only passes on their own address cannot be logged in to through
the proxy. `forum-mcp login <url> --curl` takes over a session instead: log in in the browser,
open the network tab, reload, "Copy as cURL" on the page request, paste it and press Ctrl-D.

Sessions live in the user config directory (`forum-mcp/config.json`, owner-only), or wherever
`FORUM_MCP_CONFIG` points.

## Other forum software

`internal/forum` holds the board interface and `internal/phpbb` is the only implementation.
`internal/web` (session, pacing, cookies) and `internal/markup` (post HTML to text) are there
for the next one to share.
