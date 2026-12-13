// Package forum describes a message board independently of the software running it.
package forum

import (
	"context"
	"errors"
)

// ErrLoginRequired is returned when the board refuses a guest or an expired session.
var ErrLoginRequired = errors.New("login required")

type Forum struct {
	ID          int
	Name        string
	Description string
	Category    string
	Topics      int
	Posts       int
	Subforums   []ForumRef
}

type ForumRef struct {
	ID   int
	Name string
}

type Topic struct {
	ID         int
	Title      string
	Forum      ForumRef
	Author     string
	Created    string
	Replies    int
	Views      int
	LastPostBy string
	LastPostAt string
	// Flags holds markers such as "sticky", "announce" and "locked".
	Flags []string
}

type Post struct {
	ID      int
	Author  string
	Time    string
	Subject string
	Body    string
}

// Page locates a slice of a paginated listing. Start is the offset of the
// first item; Next is the offset to request for the following page, or -1.
type Page struct {
	Total int
	Start int
	Next  int
}

type TopicList struct {
	Forum     ForumRef
	Subforums []Forum
	Topics    []Topic
	Page      Page
}

type Thread struct {
	ID    int
	Title string
	Forum ForumRef
	Posts []Post
	Page  Page
}

// ThreadRef selects a page of a thread, either by topic and offset or by a
// post that should be on the returned page.
type ThreadRef struct {
	TopicID int
	PostID  int
	Start   int
}

// Search scopes, result shapes, sort keys and canned listings a board may support.
const (
	InAll       = "all"
	InTitles    = "titles"
	InFirstPost = "first_post"
	InPosts     = "posts"

	ResultPosts  = "posts"
	ResultTopics = "topics"

	SortTime    = "time"
	SortAuthor  = "author"
	SortForum   = "forum"
	SortTitle   = "title"
	SortSubject = "subject"

	ListOwnPosts   = "own_posts"
	ListUnanswered = "unanswered"
	ListActive     = "active"
	ListNewPosts   = "new_posts"
	ListUnread     = "unread"
)

type SearchQuery struct {
	Keywords string
	Author   string
	ForumID  int
	// TopicID restricts the search to the posts of one topic.
	TopicID int
	// In is the part of posts that must match; empty means everything.
	In string
	// Results selects matching posts (the default) or the topics containing them.
	Results   string
	Sort      string
	Ascending bool
	// Days limits results to posts from the last N days; 0 means all time.
	Days int
	// List runs one of the board's canned listings instead of a keyword search.
	List  string
	Start int
}

type SearchHit struct {
	PostID  int
	TopicID int
	Topic   string
	Forum   ForumRef
	Author  string
	Time    string
	Subject string
	Excerpt string
}

// SearchResults holds Hits or Topics, depending on the shape the board answered in.
type SearchResults struct {
	Hits   []SearchHit
	Topics []Topic
	Page   Page
}

type Session struct {
	LoggedIn bool
	Username string
}

// Board is the read-only surface every supported forum software implements.
type Board interface {
	Forums(ctx context.Context) ([]Forum, error)
	Topics(ctx context.Context, forumID, start int) (*TopicList, error)
	Thread(ctx context.Context, ref ThreadRef) (*Thread, error)
	Search(ctx context.Context, q SearchQuery) (*SearchResults, error)
	Session(ctx context.Context) (Session, error)
}
