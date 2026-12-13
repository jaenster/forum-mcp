package phpbb

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

func load(t *testing.T, name string) *goquery.Document {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	doc, err := goquery.NewDocumentFromReader(f)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestParseForums(t *testing.T) {
	forums := parseForums(load(t, "index.html"))
	if len(forums) == 0 {
		t.Fatal("no forums parsed")
	}
	f := forums[0]
	if f.ID != 1 || f.Name != "Staff Announcements" || f.Category != "The Phrozen Keep Forums" {
		t.Errorf("first forum = %+v", f)
	}
	if f.Topics == 0 || f.Posts == 0 || !strings.HasPrefix(f.Description, "Check here") {
		t.Errorf("first forum details = %+v", f)
	}
	subforums := 0
	for _, f := range forums {
		subforums += len(f.Subforums)
	}
	if subforums == 0 {
		t.Error("no subforums parsed")
	}
}

func TestParseTopics(t *testing.T) {
	list := parseTopics(load(t, "forum.html"))
	if list.Forum.Name != "Code Editing" {
		t.Errorf("forum name = %q", list.Forum.Name)
	}
	if list.Page.Total < 3000 || list.Page.Start != 0 || list.Page.Next != 50 {
		t.Errorf("page = %+v", list.Page)
	}
	if len(list.Topics) < 25 {
		t.Fatalf("parsed %d topics", len(list.Topics))
	}
	first := list.Topics[0]
	if first.ID != 67072 || first.Title != "forum reorganisation" || first.Author != "kingpin" {
		t.Errorf("first topic = %+v", first)
	}
	if first.Replies == 0 || first.Views == 0 || first.LastPostBy == "" || first.LastPostAt == "" {
		t.Errorf("first topic details = %+v", first)
	}
	if len(first.Flags) != 1 || first.Flags[0] != "announce" {
		t.Errorf("first topic flags = %v", first.Flags)
	}
}

func TestParseThread(t *testing.T) {
	base, _ := url.Parse("https://d2mods.info/forum/")
	th := parseThread(load(t, "topic.html"), base)
	if th.ID != 67072 || th.Title != "forum reorganisation" || th.Forum.ID != 1 {
		t.Errorf("thread = %d %q forum %+v", th.ID, th.Title, th.Forum)
	}
	if th.Page.Total != 13 || th.Page.Next != -1 || len(th.Posts) != 13 {
		t.Errorf("page = %+v with %d posts", th.Page, len(th.Posts))
	}
	for _, p := range th.Posts {
		if p.ID == 0 || p.Author == "" || p.Time == "" || p.Body == "" {
			t.Errorf("incomplete post %+v", p)
		}
	}
}

func TestRenderText(t *testing.T) {
	const post = `<div class="content">Hi<br>there <img class="smilies" src="x.gif" alt=":P">
<blockquote><div><cite>Bob wrote:</cite>first<br>second</div></blockquote>
<div class="codebox"><p>Code: <a href="#">Select all</a></p><pre><code>a  b
  c</code></pre></div>
see <a href="./viewtopic.php?t=5&amp;sid=abc">this topic</a> and <a href="https://example.com/x">https://example.com/x</a></div>`
	doc, _ := goquery.NewDocumentFromReader(strings.NewReader(post))
	base, _ := url.Parse("https://board.example/forum/")
	got := renderText(doc.Find(".content"), base)
	want := "Hi\nthere :P\n> Bob wrote:\n> first\n> second\n```\na  b\n  c\n```\nsee this topic (https://board.example/forum/viewtopic.php?t=5) and https://example.com/x"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
