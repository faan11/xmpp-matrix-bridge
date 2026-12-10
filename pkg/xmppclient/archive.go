package xmppclient

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mau.fi/util/random"
	"mellium.im/xmpp/jid"

	"xmppmatrixbridge/pkg/xmppproto"
)

// ArchiveQuery selects messages of the account's archive (XEP-0313).
type ArchiveQuery struct {
	// With limits the query to the chat with this bare JID.
	With string
	// Start and End limit the time range.
	Start, End time.Time
	// After returns the messages after this archive ID (paging forward).
	After string
	// Before returns the messages before this archive ID (paging backward);
	// LastPage returns the newest messages. Use at most one of After, Before and LastPage.
	Before   string
	LastPage bool
	// Max is the page size.
	Max int
}

// ArchivedMessage is one message of an archive page.
type ArchivedMessage struct {
	// ID is the archive ID, the same as the server's XEP-0359 stanza-id.
	ID string
	// Message is the archived stanza. Its Delay holds the archive time if it had none.
	Message *xmppproto.Message
}

// ArchivePage is a page of results, oldest first.
type ArchivePage struct {
	Messages []ArchivedMessage
	// Complete is set when the page reaches the end of the results in the
	// paging direction.
	Complete bool
	// First and Last are the archive IDs at the edges of the page.
	First, Last string
}

type archiveCollector struct {
	messages []ArchivedMessage
}

// QueryArchive runs one archive query and returns its page of results.
func (c *Client) QueryArchive(ctx context.Context, q ArchiveQuery) (*ArchivePage, error) {
	form := &xmppproto.DataForm{Type: "submit", Fields: []xmppproto.DataFormField{
		{Var: "FORM_TYPE", Type: "hidden", Values: []string{xmppproto.NSMAM}},
	}}
	if q.With != "" {
		form.Fields = append(form.Fields, xmppproto.DataFormField{Var: "with", Values: []string{q.With}})
	}
	if !q.Start.IsZero() {
		form.Fields = append(form.Fields, xmppproto.DataFormField{Var: "start", Values: []string{q.Start.UTC().Format(time.RFC3339Nano)}})
	}
	if !q.End.IsZero() {
		form.Fields = append(form.Fields, xmppproto.DataFormField{Var: "end", Values: []string{q.End.UTC().Format(time.RFC3339Nano)}})
	}
	set := &xmppproto.RSMSet{Max: q.Max, After: q.After}
	if q.Before != "" || q.LastPage {
		set.Before = &q.Before
	}
	queryID := random.String(16)
	collector := &archiveCollector{}
	c.archiveLock.Lock()
	c.archiveQueries[queryID] = collector
	c.archiveLock.Unlock()
	defer func() {
		c.archiveLock.Lock()
		delete(c.archiveQueries, queryID)
		c.archiveLock.Unlock()
	}()

	var fin xmppproto.MAMFin
	err := c.IQ(ctx, "", "set", &xmppproto.MAMQuery{QueryID: queryID, Form: form, Set: set}, &fin)
	if err != nil {
		return nil, err
	}
	// The read loop delivers all results before the IQ result that ends them.
	c.archiveLock.Lock()
	page := &ArchivePage{Messages: collector.messages, Complete: fin.Complete}
	c.archiveLock.Unlock()
	if fin.Set != nil {
		page.Last = fin.Set.Last
		if fin.Set.First != nil {
			page.First = fin.Set.First.ID
		}
	}
	return page, nil
}

// Inject queues a message for the Message handler as if it had just been
// received, after the messages already queued. Archive results go through
// it to be handled in order with live messages.
func (c *Client) Inject(msg *xmppproto.Message) {
	c.queue.push(msg)
}

var errNotOwnArchive = errors.New("archive result not from the account's own archive")

// collectArchiveResult takes an archive result for a running query. It
// reports whether the message was an archive result, which never goes to
// the handlers. Results must come from the account itself: anyone else could
// forge messages that way.
func (c *Client) collectArchiveResult(msg *xmppproto.Message) (bool, error) {
	if msg.MAMResult == nil {
		return false, nil
	}
	if msg.From != "" {
		from, err := jid.Parse(msg.From)
		if err != nil || !from.Equal(c.JID.Bare()) {
			return true, errNotOwnArchive
		}
	}
	result := msg.MAMResult
	inner := result.Forwarded.Message
	if inner == nil {
		return true, fmt.Errorf("archive result %s without message", result.ID)
	}
	if inner.Delay == nil {
		inner.Delay = result.Forwarded.Delay
	}
	c.archiveLock.Lock()
	defer c.archiveLock.Unlock()
	collector, ok := c.archiveQueries[result.QueryID]
	if !ok {
		return true, nil
	}
	collector.messages = append(collector.messages, ArchivedMessage{ID: result.ID, Message: inner})
	return true, nil
}
