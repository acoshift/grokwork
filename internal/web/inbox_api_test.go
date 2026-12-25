package web

import (
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/inbox"
)

type inboxReply struct {
	Items []struct {
		Seq     int64
		Kind    string
		Subject string
		URL     string
		Unread  bool
	}
}

func TestInboxAPI(t *testing.T) {
	srv := twoProjectAuthServer(t)
	queue := func(actor, kind, subject, project string) {
		t.Helper()
		if err := srv.bot.QueueInbox(actor, kind, subject, "the body", "/sessions/w_1", "w_1", project); err != nil {
			t.Fatal(err)
		}
	}
	member := signIn(t, srv, "member-1", config.WebRoleMember)
	member.get("/inbox").want(200, `"items":[]`)

	queue("member-1", inbox.KindRunDone, "run done", "public")
	queue("member-1", inbox.KindRunDone, "SECRET run", "secret")
	queue("member-1", inbox.KindSLABreached, "SLA · WEBAPP-14", "public")
	queue("member-1", inbox.KindSLABreached, "SLA · SECRET-1", "secret")
	queue("admin-1", inbox.KindRunDone, "for the admin", "public")

	list := func() inboxReply {
		t.Helper()
		var out inboxReply
		member.get("/inbox").want(200, "run done", "WEBAPP-14", inbox.KindSLABreached, "the body", "/sessions/w_1").
			wantNot("SECRET", "for the admin").json(&out)
		if len(out.Items) != 2 {
			t.Fatalf("items=%+v", out.Items)
		}
		return out
	}
	// A read of the list marks nothing.
	for range 2 {
		for _, it := range list().Items {
			if !it.Unread {
				t.Fatalf("read already: %+v", it)
			}
		}
	}

	first := list().Items[0]
	member.post("/inbox/read", map[string]any{"seq": first.Seq}).want(200)
	for _, it := range list().Items {
		if it.Unread == (it.Seq == first.Seq) {
			t.Fatalf("after marking %d: %+v", first.Seq, it)
		}
	}
	member.post("/inbox/read", nil).want(400)
	member.post("/inbox/read", map[string]any{"all": true}).want(200)
	if n := srv.bot.Inbox().UnreadCount("member-1"); n != 0 {
		t.Fatalf("unread=%d after mark all", n)
	}
	if n := srv.bot.Inbox().UnreadCount("admin-1"); n != 1 {
		t.Fatalf("another person's unread=%d", n)
	}
}
