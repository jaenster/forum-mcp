package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/jaenster/forum-mcp/internal/boards"
	"github.com/jaenster/forum-mcp/internal/login"
	"github.com/jaenster/forum-mcp/internal/server"
	"github.com/jaenster/forum-mcp/internal/store"
	"github.com/jaenster/forum-mcp/internal/web"
)

const version = "0.1.0"

const usage = `forum-mcp - read-only MCP server for phpBB forums

Usage:
  forum-mcp add <url>       register a board to browse as a guest
  forum-mcp login <url>     log in to a board through your browser
                            (--no-browser only prints the address to visit;
                            --curl takes over a session pasted as "Copy as cURL")
  forum-mcp logout [site]   forget a board's login
  forum-mcp use <site>      make a board the default
  forum-mcp sites           list registered boards
  forum-mcp fetch <url>     print a page as the server receives it
  forum-mcp install         register the server with Claude Code and Claude Desktop
                            (--print shows what would be done)
  forum-mcp serve           run the MCP server on stdio
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := run(ctx, os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "forum-mcp:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cmd string, args []string) error {
	arg, flags := "", map[string]bool{}
	for _, a := range args {
		if strings.HasPrefix(a, "--") {
			flags[a] = true
		} else if arg == "" {
			arg = a
		}
	}
	switch cmd {
	case "serve":
		return server.Run(ctx, version)
	case "add":
		return add(ctx, arg)
	case "login":
		return logIn(ctx, arg, !flags["--no-browser"], flags["--curl"], args)
	case "logout":
		return logOut(arg)
	case "use":
		return use(arg)
	case "sites":
		return sites()
	case "fetch":
		return fetch(ctx, arg)
	case "install":
		return install(flags["--print"])
	case "version", "--version":
		fmt.Println(version)
		return nil
	case "help", "--help", "-h":
		fmt.Print(usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
}

func add(ctx context.Context, raw string) error {
	u, err := store.NormalizeURL(raw)
	if err != nil {
		return err
	}
	if _, err := boards.Open(u, nil, nil).Session(ctx); err != nil {
		return err
	}
	cfg, err := store.Load()
	if err != nil {
		return err
	}
	if _, exists := cfg.Sites[store.Key(u)]; exists {
		return fmt.Errorf("%s is already registered", store.Key(u))
	}
	key := cfg.Put(u, &store.Site{})
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Printf("Added %s (guest).\n", key)
	return nil
}

func logIn(ctx context.Context, raw string, browser, fromCurl bool, args []string) error {
	cfg, err := store.Load()
	if err != nil {
		return err
	}
	// Accept a registered name as well as a URL.
	if _, saved, err := cfg.Resolve(raw); err == nil {
		raw = saved.URL
	}
	u, err := store.NormalizeURL(raw)
	if err != nil {
		return err
	}

	var res *login.Result
	switch {
	case fromCurl && slices.Contains(args, "curl"):
		// The copied command was pasted on the command line itself.
		if res, err = login.FromCurlArgs(args[slices.Index(args, "curl"):], u); err != nil {
			return err
		}
	case fromCurl:
		fmt.Printf("Open %s in your browser while logged in, open the developer tools' network tab, reload,\n", u)
		fmt.Println("right-click the page request, choose \"Copy as cURL\" and paste it here. Finish with Ctrl-D.")
		pasted, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		if res, err = login.FromCurl(string(pasted), u); err != nil {
			return err
		}
	default:
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		res, err = login.Run(ctx, u, func(target string) {
			fmt.Printf("Log in to %s in your browser. If it did not open, visit:\n  %s\n", u.Host, target)
			fmt.Println("The page is served through forum-mcp on this machine so it can pick up the session; your password is passed on to the board and not stored.")
			if browser {
				openBrowser(target)
			}
		})
		if err != nil {
			return err
		}
	}

	site := &store.Site{Cookies: res.Cookies, Headers: res.Headers, HeaderOrder: res.HeaderOrder}
	sess, err := boards.Open(u, site, nil).Session(ctx)
	if err != nil {
		return err
	}
	if !sess.LoggedIn {
		return errors.New("the board did not accept the session; nothing was saved")
	}
	site.Username = sess.Username

	// Reload: the browser round trip took a while and another process may have saved.
	if cfg, err = store.Load(); err != nil {
		return err
	}
	key := cfg.Put(u, site)
	if err := cfg.Save(); err != nil {
		return err
	}
	if sess.Username == "" {
		fmt.Printf("Logged in to %s.\n", key)
		return nil
	}
	fmt.Printf("Logged in to %s as %s.\n", key, sess.Username)
	return nil
}

func logOut(name string) error {
	cfg, err := store.Load()
	if err != nil {
		return err
	}
	key, site, err := cfg.Resolve(name)
	if err != nil {
		return err
	}
	site.Cookies, site.Headers, site.HeaderOrder, site.Username = nil, nil, nil, ""
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Printf("Forgot the login for %s; it is now browsed as a guest.\n", key)
	return nil
}

func use(name string) error {
	cfg, err := store.Load()
	if err != nil {
		return err
	}
	if name == "" {
		return errors.New("which board?")
	}
	key, _, err := cfg.Resolve(name)
	if err != nil {
		return err
	}
	cfg.Default = key
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Printf("%s is now the default board.\n", key)
	return nil
}

func sites() error {
	cfg, err := store.Load()
	if err != nil {
		return err
	}
	if len(cfg.Sites) == 0 {
		fmt.Println("No boards registered. Use `forum-mcp add <url>` or `forum-mcp login <url>`.")
		return nil
	}
	for _, key := range cfg.Keys() {
		who := "guest"
		if s := cfg.Sites[key]; len(s.Cookies) > 0 {
			who = "logged in as " + s.Username
		}
		mark := " "
		if key == cfg.Default {
			mark = "*"
		}
		fmt.Printf("%s %s (%s)\n", mark, key, who)
	}
	return nil
}

// fetch prints a page as the server would receive it, using the saved
// session when the page belongs to a registered board.
func fetch(ctx context.Context, raw string) error {
	target, err := url.Parse(raw)
	if err != nil || target.Host == "" {
		return fmt.Errorf("not a URL: %s", raw)
	}
	cfg, err := store.Load()
	if err != nil {
		return err
	}
	var site *store.Site
	var session web.SessionStore
	for _, key := range cfg.Keys() {
		if u, err := store.NormalizeURL(cfg.Sites[key].URL); err == nil && u.Host == target.Host {
			site, session = cfg.Sites[key], store.Session(key)
		}
	}
	status, body, err := web.New(&url.URL{Scheme: target.Scheme, Host: target.Host, Path: "/"}, site, session, web.Dialect{BrowserOnly: true}).Raw(ctx, raw)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "HTTP %d, %d bytes\n", status, len(body))
	_, err = os.Stdout.Write(body)
	return err
}

func openBrowser(target string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	cmd.Start()
}

// install registers this binary as an MCP server with the Claude clients
// found on the machine.
func install(dryRun bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	found := false

	if claude, err := exec.LookPath("claude"); err == nil {
		found = true
		args := []string{"mcp", "add", "--scope", "user", "forum", "--", exe, "serve"}
		if dryRun {
			fmt.Printf("Claude Code: would run %s %q\n", claude, args)
		} else if out, err := exec.Command(claude, args...).CombinedOutput(); err != nil {
			fmt.Printf("Claude Code: %s", out)
		} else {
			fmt.Println("Claude Code: registered as \"forum\".")
		}
	}

	if path := desktopConfig(); path != "" {
		if _, err := os.Stat(filepath.Dir(path)); err == nil {
			found = true
			if dryRun {
				fmt.Printf("Claude Desktop: would add mcpServers.forum to %s\n", path)
			} else if err := patchDesktop(path, exe); err != nil {
				return fmt.Errorf("Claude Desktop: %w", err)
			} else {
				fmt.Println("Claude Desktop: registered as \"forum\"; restart the app to load it.")
			}
		}
	}

	if !found {
		fmt.Printf("No Claude client found. Configure your MCP client to run:\n  %s serve\n", exe)
	}
	return nil
}

func desktopConfig() string {
	switch runtime.GOOS {
	case "darwin":
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	case "windows":
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			return filepath.Join(appdata, "Claude", "claude_desktop_config.json")
		}
		return ""
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "Claude", "claude_desktop_config.json")
}

func patchDesktop(path, exe string) error {
	config := map[string]any{}
	data, err := os.ReadFile(path)
	if err == nil && len(data) > 0 {
		if err := json.Unmarshal(data, &config); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	servers, _ := config["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	servers["forum"] = map[string]any{"command": exe, "args": []string{"serve"}}
	config["mcpServers"] = servers
	out, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o600)
}
