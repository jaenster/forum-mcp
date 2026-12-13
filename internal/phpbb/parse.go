package phpbb

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"

	"github.com/jaenster/forum-mcp/internal/forum"
	"github.com/jaenster/forum-mcp/internal/markup"
)

const userSel = ".username, .username-coloured"

var (
	firstNumber = regexp.MustCompile(`\d[\d.,]*`)
	floodNotice = regexp.MustCompile(`try again in (\d+) seconds?`)
)

// floodWait returns how long the board asked to wait before searching again,
// or zero when err is not its flood notice or the wait is unreasonable.
func floodWait(err error) time.Duration {
	if err == nil {
		return 0
	}
	m := floodNotice.FindStringSubmatch(err.Error())
	if m == nil {
		return 0
	}
	if n, _ := strconv.Atoi(m[1]); n > 0 && n <= 30 {
		return time.Duration(n+1) * time.Second
	}
	return 0
}

func (c *Client) Forums(ctx context.Context) ([]forum.Forum, error) {
	doc, err := c.get(ctx, "index.php", nil)
	if err != nil {
		return nil, err
	}
	return parseForums(doc), nil
}

func (c *Client) Topics(ctx context.Context, forumID, start int) (*forum.TopicList, error) {
	q := url.Values{"f": {strconv.Itoa(forumID)}}
	if start > 0 {
		q.Set("start", strconv.Itoa(start))
	}
	doc, err := c.get(ctx, "viewforum.php", q)
	if err != nil {
		return nil, err
	}
	list := parseTopics(doc)
	list.Forum.ID = forumID
	return list, nil
}

func (c *Client) Thread(ctx context.Context, ref forum.ThreadRef) (*forum.Thread, error) {
	q := url.Values{}
	switch {
	case ref.PostID > 0:
		q.Set("p", strconv.Itoa(ref.PostID))
	case ref.TopicID > 0:
		q.Set("t", strconv.Itoa(ref.TopicID))
		if ref.Start > 0 {
			q.Set("start", strconv.Itoa(ref.Start))
		}
	default:
		return nil, errors.New("a topic id or post id is required")
	}
	doc, err := c.get(ctx, "viewtopic.php", q)
	if err != nil {
		return nil, err
	}
	return parseThread(doc, c.Base()), nil
}

func (c *Client) Search(ctx context.Context, sq forum.SearchQuery) (*forum.SearchResults, error) {
	q, err := searchParams(sq)
	if err != nil {
		return nil, err
	}
	doc, err := c.get(ctx, "search.php", q)
	// Boards rate-limit searches per user; sit out the interval once.
	if wait := floodWait(err); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		doc, err = c.get(ctx, "search.php", q)
	}
	if err != nil {
		return nil, err
	}
	res := parseSearch(doc, c.Base())
	return res, nil
}

func (c *Client) Session(ctx context.Context) (forum.Session, error) {
	doc, err := c.get(ctx, "index.php", nil)
	if err != nil {
		return forum.Session{}, err
	}
	s := forum.Session{LoggedIn: loggedIn(doc)}
	if s.LoggedIn {
		s.Username = clean(doc.Find(".header-profile").Find(userSel).First().Text())
	}
	return s, nil
}

var (
	searchIn     = map[string]string{forum.InAll: "all", forum.InTitles: "titleonly", forum.InFirstPost: "firstpost", forum.InPosts: "msgonly"}
	searchSort   = map[string]string{forum.SortTime: "t", forum.SortAuthor: "a", forum.SortForum: "f", forum.SortTitle: "i", forum.SortSubject: "s"}
	searchShape  = map[string]string{forum.ResultPosts: "posts", forum.ResultTopics: "topics"}
	searchCanned = map[string]string{forum.ListOwnPosts: "egosearch", forum.ListUnanswered: "unanswered", forum.ListActive: "active_topics", forum.ListNewPosts: "newposts", forum.ListUnread: "unreadposts"}
)

// searchParams translates a query into search.php's parameters.
func searchParams(sq forum.SearchQuery) (url.Values, error) {
	q := url.Values{}
	pick := func(param, value string, known map[string]string) error {
		if value == "" {
			return nil
		}
		v, ok := known[value]
		if !ok {
			return fmt.Errorf("unsupported search option %q", value)
		}
		q.Set(param, v)
		return nil
	}

	if sq.List != "" {
		if err := pick("search_id", sq.List, searchCanned); err != nil {
			return nil, err
		}
	} else {
		if sq.Keywords == "" && sq.Author == "" {
			return nil, errors.New("search needs keywords, an author or a list")
		}
		if sq.Keywords != "" {
			q.Set("keywords", sq.Keywords)
		}
		if sq.Author != "" {
			q.Set("author", sq.Author)
		}
		if err := pick("sf", sq.In, searchIn); err != nil {
			return nil, err
		}
		q.Set("sr", "posts")
	}
	if err := pick("sr", sq.Results, searchShape); err != nil {
		return nil, err
	}
	if err := pick("sk", sq.Sort, searchSort); err != nil {
		return nil, err
	}
	if sq.Ascending {
		q.Set("sd", "a")
	}
	if sq.ForumID > 0 {
		q.Set("fid[]", strconv.Itoa(sq.ForumID))
	}
	if sq.TopicID > 0 {
		q.Set("t", strconv.Itoa(sq.TopicID))
	}
	if sq.Days > 0 {
		q.Set("st", strconv.Itoa(sq.Days))
	}
	if sq.Start > 0 {
		q.Set("start", strconv.Itoa(sq.Start))
	}
	return q, nil
}

func parseForums(doc *goquery.Document) []forum.Forum {
	var out []forum.Forum
	doc.Find(".forabg").Each(func(_ int, block *goquery.Selection) {
		category := clean(block.Find("li.header dt").First().Text())
		block.Find("ul.forums > li.row").Each(func(_ int, row *goquery.Selection) {
			if f, ok := parseForumRow(row); ok {
				f.Category = category
				out = append(out, f)
			}
		})
	})
	return out
}

func parseForumRow(row *goquery.Selection) (forum.Forum, bool) {
	title := row.Find("a.forumtitle").First()
	f := forum.Forum{
		ID:     hrefInt(title, "f"),
		Name:   clean(title.Text()),
		Topics: number(row.Find("dd.topics").First()),
		Posts:  number(row.Find("dd.posts").First()),
	}
	if f.ID == 0 {
		return f, false
	}

	// The description is the loose text between the title and the first
	// labelled section (moderators, subforums) of the cell.
	var desc strings.Builder
	for n := title.Get(0).NextSibling; n != nil; n = n.NextSibling {
		if n.Type == html.ElementNode && (n.Data == "strong" || n.Data == "div") {
			break
		}
		if n.Type == html.ElementNode && n.Data == "br" {
			desc.WriteString(" ")
			continue
		}
		desc.WriteString(goquery.NewDocumentFromNode(n).Text())
	}
	f.Description = clean(desc.String())

	row.Find("a.subforum").Each(func(_ int, a *goquery.Selection) {
		if id := hrefInt(a, "f"); id > 0 {
			f.Subforums = append(f.Subforums, forum.ForumRef{ID: id, Name: clean(a.Text())})
		}
	})
	return f, true
}

func parseTopics(doc *goquery.Document) *forum.TopicList {
	list := &forum.TopicList{
		Forum:     forum.ForumRef{Name: clean(doc.Find("h2.forum-title").First().Text())},
		Subforums: parseForums(doc),
		Topics:    parseTopicRows(doc),
		Page:      parsePage(doc),
	}
	return list
}

// parseTopicRows reads a topic listing, as shown by a forum and by a search
// that answers in topics.
func parseTopicRows(doc *goquery.Document) []forum.Topic {
	var topics []forum.Topic
	doc.Find("ul.topiclist.topics > li.row").Each(func(_ int, row *goquery.Selection) {
		title := row.Find("a.topictitle").First()
		// The cell naming the starter carries .topic-poster in a forum but not
		// in search results.
		poster := row.Find(".list-inner div.responsive-hide").First()
		board := poster.Find(`a[href*="viewforum.php"]`).First()
		t := forum.Topic{
			ID:         hrefInt(title, "t"),
			Title:      clean(title.Text()),
			Forum:      forum.ForumRef{ID: hrefInt(board, "f"), Name: clean(board.Text())},
			Author:     clean(poster.Find(userSel).First().Text()),
			Created:    timeOf(poster),
			Replies:    number(row.Find("dd.posts").First()),
			Views:      number(row.Find("dd.views").First()),
			LastPostBy: clean(row.Find("dd.lastpost").Find(userSel).First().Text()),
			LastPostAt: timeOf(row.Find("dd.lastpost")),
		}
		if t.ID == 0 {
			return
		}
		classes := row.AttrOr("class", "") + " " + row.Find("dl").First().AttrOr("class", "")
		for _, flag := range []string{"sticky", "announce", "locked", "moved"} {
			if strings.Contains(classes, flag) {
				t.Flags = append(t.Flags, flag)
			}
		}
		topics = append(topics, t)
	})
	return topics
}

func parseThread(doc *goquery.Document, base *url.URL) *forum.Thread {
	title := doc.Find("h2.topic-title a").First()
	th := &forum.Thread{
		ID:    hrefInt(title, "t"),
		Title: clean(title.Text()),
		Page:  parsePage(doc),
	}
	if crumb := doc.Find(`#nav-breadcrumbs a[href*="viewforum.php"]`).Last(); crumb.Length() > 0 {
		th.Forum = forum.ForumRef{ID: hrefInt(crumb, "f"), Name: clean(crumb.Text())}
	}
	doc.Find("div.post").Each(func(_ int, post *goquery.Selection) {
		id, err := strconv.Atoi(strings.TrimPrefix(post.AttrOr("id", ""), "p"))
		if err != nil {
			return
		}
		author := post.Find(".postprofile").Find(userSel).First()
		if author.Length() == 0 {
			author = post.Find("p.author").Find(userSel).First()
		}
		p := forum.Post{
			ID:      id,
			Author:  clean(author.Text()),
			Time:    timeOf(post.Find("p.author")),
			Subject: clean(post.Find(".postbody h3").First().Text()),
			Body:    markup.Text(post.Find(".postbody .content").First(), base),
		}
		post.Find(".postbody dl.attachbox a.postlink, .postbody dl.file a.postlink").Each(func(_ int, a *goquery.Selection) {
			p.Body += "\n[attachment: " + clean(a.Text()) + " " + markup.Abs(base, a.AttrOr("href", "")) + "]"
		})
		th.Posts = append(th.Posts, p)
	})
	return th
}

func parseSearch(doc *goquery.Document, base *url.URL) *forum.SearchResults {
	res := &forum.SearchResults{Page: parsePage(doc), Topics: parseTopicRows(doc)}
	if res.Page.Total == 0 {
		res.Page.Total = number(doc.Find(".searchresults-title").First())
	}
	doc.Find("div.search.post").Each(func(_ int, hit *goquery.Selection) {
		subject := hit.Find(".postbody h3 a").First()
		profile := hit.Find(".postprofile")
		topic := profile.Find(`a[href*="viewtopic.php"]`).First()
		board := profile.Find(`a[href*="viewforum.php"]`).First()
		h := forum.SearchHit{
			PostID:  hrefInt(subject, "p"),
			TopicID: hrefInt(topic, "t"),
			Topic:   clean(topic.Text()),
			Forum:   forum.ForumRef{ID: hrefInt(board, "f"), Name: clean(board.Text())},
			Author:  clean(profile.Find(userSel).First().Text()),
			Time:    clean(profile.Find(".search-result-date").First().Text()),
			Subject: clean(subject.Text()),
			Excerpt: markup.Text(hit.Find(".postbody .content").First(), base),
		}
		if h.TopicID == 0 {
			h.TopicID = hrefInt(subject, "t")
		}
		res.Hits = append(res.Hits, h)
	})
	return res
}

// parsePage reads the pagination bar: the item total it leads with, the
// offset of the current page and the offset of the next one.
func parsePage(doc *goquery.Document) forum.Page {
	bar := doc.Find(".pagination").First()
	page := forum.Page{Total: number(bar), Next: -1}

	perPage, active := 0, 1
	bar.Find("li").Each(func(_ int, li *goquery.Selection) {
		n, err := strconv.Atoi(clean(li.Text()))
		if err != nil {
			return
		}
		if li.HasClass("active") {
			active = n
		} else if start := hrefInt(li.Find("a"), "start"); n > 1 && start > 0 {
			perPage = start / (n - 1)
		}
	})
	page.Start = (active - 1) * perPage
	if next := bar.Find("li.next a").First(); next.Length() > 0 {
		page.Next = hrefInt(next, "start")
	}
	return page
}

func clean(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// number reads the leading count of a cell such as "1,234 Topics".
func number(sel *goquery.Selection) int {
	digits := strings.NewReplacer(",", "", ".", "").Replace(firstNumber.FindString(sel.Text()))
	n, _ := strconv.Atoi(digits)
	return n
}

func hrefInt(a *goquery.Selection, param string) int {
	u, err := url.Parse(a.AttrOr("href", ""))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(u.Query().Get(param))
	return n
}

// timeOf prefers the machine-readable timestamp over the board's localised one.
func timeOf(sel *goquery.Selection) string {
	t := sel.Find("time").First()
	if v, ok := t.Attr("datetime"); ok {
		return v
	}
	return clean(t.Text())
}
