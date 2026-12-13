package toon

import "testing"

func TestDoc(t *testing.T) {
	d := &Doc{}
	d.Field("site", "example.org/forum")
	d.Field("total", 2)
	d.Table("posts", []string{"id", "author", "subject", "body"}, [][]any{
		{1, "bob", "Re: hello, world", d.Text("body p1", "line one\nline two")},
		{2, "42", "", d.Text("body p2", "short")},
	})
	d.Table("empty", []string{"id"}, nil)
	want := `site: example.org/forum
total: 2
posts[2]{id,author,subject,body}:
  1,bob,"Re: hello, world",<see text block 1>
  2,"42","",short
empty[0]:

--- 1: body p1 ---
line one
line two`
	if got := d.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
