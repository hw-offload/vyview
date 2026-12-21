package live

import (
	"context"
	"testing"

	"github.com/hw-offload/vyview/internal/logs"
	"github.com/hw-offload/vyview/internal/ring"
)

// A journal entry opened from the list stays reachable after newer lines push
// it off the newest page: the page is then read back from that entry.
func TestLogsPageKeepsASelectedEntryThatScrolledAway(t *testing.T) {
	var asked []logs.PageQuery
	p := NewProvider(ring.NewStore(4))
	p.JournalPageFn = func(_ context.Context, q logs.PageQuery) (logs.Page, error) {
		asked = append(asked, q)
		if q.At == "s=old;i=1" {
			return logs.Page{Entries: []logs.Entry{{Cursor: "s=old;i=1", Unit: "sshd", Message: "the one"}}, Newer: "s=old;i=1"}, nil
		}
		return logs.Page{Entries: []logs.Entry{{Cursor: "s=new;i=9", Unit: "kea-dhcp6", Message: "newer"}}}, nil
	}
	page, err := p.LogsPage(context.Background(), logs.PageQuery{Window: "1h", Priority: 7, Select: "s=old;i=1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if recs := page.Sections[0].Records; len(recs) != 1 || recs[0].ID != "j-s=old;i=1" || page.LogSummary.Newer == "" {
		t.Fatalf("records = %+v, summary = %+v", recs, page.LogSummary)
	}
	asked = nil
	if _, err := p.LogsPage(context.Background(), logs.PageQuery{Window: "1h", Priority: 7, Select: "s=new;i=9"}, ""); err != nil || len(asked) > 1 {
		t.Fatalf("an entry still on the newest page needs no second read: %d reads, %v", len(asked), err)
	}
}
