package login

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jaenster/forum-mcp/internal/browser"
	"github.com/jaenster/forum-mcp/internal/store"
)

// FromCurl takes over a session from the browser's "Copy as cURL" of a page
// request to the board: its cookies, and its headers in the order sent.
// This is the way in for boards whose login a proxy cannot serve, because a
// bot check there only passes in the browser on the board's own address.
func FromCurl(command string, base *url.URL) (*Result, error) {
	args, err := shellWords(command)
	if err != nil {
		return nil, err
	}
	return FromCurlArgs(args, base)
}

// FromCurlArgs is FromCurl for a command the shell has already split, as
// when it is pasted after the login command instead of into it.
func FromCurlArgs(args []string, base *url.URL) (*Result, error) {
	if len(args) == 0 || !strings.HasPrefix(args[0], "curl") {
		return nil, errors.New("that is not a curl command; use \"Copy as cURL\" in the browser's network tab")
	}

	header := http.Header{}
	var order []string
	cookies, target := "", ""
	for i := 1; i < len(args); i++ {
		arg := args[i]
		value := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch arg {
		case "-H", "--header":
			name, v, ok := strings.Cut(value(), ":")
			if !ok {
				continue
			}
			name = http.CanonicalHeaderKey(strings.TrimSpace(name))
			if name == "Cookie" {
				cookies = strings.TrimSpace(v)
			}
			header.Set(name, strings.TrimSpace(v))
			order = append(order, name)
		case "-b", "--cookie":
			cookies = value()
		case "-A", "--user-agent":
			header.Set("User-Agent", value())
			order = append(order, "User-Agent")
		case "-X", "--request", "-d", "--data", "--data-raw", "--data-binary", "-e", "--referer", "-o", "--output":
			value()
		default:
			if !strings.HasPrefix(arg, "-") && target == "" {
				target = arg
			}
		}
	}

	u, err := url.Parse(target)
	if err != nil || u.Host != base.Host {
		return nil, errors.New("the copied request is not for " + base.Host)
	}
	if header.Get("User-Agent") == "" || cookies == "" {
		return nil, errors.New("the copied request has no cookies or user agent; copy a page request made while logged in")
	}

	res := &Result{}
	res.Headers, res.HeaderOrder = browser.Capture(header, order)
	for _, pair := range strings.Split(cookies, ";") {
		if name, value, ok := strings.Cut(strings.TrimSpace(pair), "="); ok && name != "" {
			res.Cookies = append(res.Cookies, store.Cookie{Name: name, Value: value})
		}
	}
	return res, nil
}

// shellWords splits a POSIX shell command line, honouring quotes, backslash
// escapes and line continuations.
func shellWords(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'':
			inWord = true
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, errors.New("unterminated quote in the pasted command")
			}
			cur.WriteString(s[i+1 : i+1+end])
			i += end + 1
		case c == '"':
			inWord = true
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				cur.WriteByte(s[i])
			}
			if i >= len(s) {
				return nil, errors.New("unterminated quote in the pasted command")
			}
		case c == '\\' && i+1 < len(s):
			i++
			if s[i] != '\n' {
				inWord = true
				cur.WriteByte(s[i])
			}
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			inWord = true
			cur.WriteByte(c)
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}
