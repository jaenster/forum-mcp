package markup

import (
	"net/url"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

func render(t *testing.T, post string) string {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(post))
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("https://board.example/forum/")
	return Text(doc.Find(".content"), base)
}

func TestText(t *testing.T) {
	const post = `<div class="content">Hi<br>there <img class="smilies" src="x.gif" alt=":P">
<blockquote><div><cite>Bob wrote:</cite>first<br>second</div></blockquote>
<div class="codebox"><p>Code: <a href="#">Select all</a></p><pre><code>a  b
  c</code></pre></div>
see <a href="./viewtopic.php?t=5&amp;sid=abc">this topic</a> and <a href="https://example.com/x">https://example.com/x</a></div>`
	want := "Hi\nthere :P\n> Bob wrote:\n> first\n> second\n```\na  b\n  c\n```\nsee this topic (https://board.example/forum/viewtopic.php?t=5) and https://example.com/x"
	if got := render(t, post); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
