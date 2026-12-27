package server

import (
	"errors"
	"strings"
	"testing"

	"ur-backupos/internal/state"
)

func TestLedgerPageEndsAtTheLastPage(t *testing.T) {
	read := func(q state.AuditQuery) ([]int, int, error) {
		var out []int
		for i := q.Skip; i < min(q.Skip+q.Limit, 60); i++ {
			out = append(out, 60-i)
		}
		return out, 60, nil
	}
	for asked, want := range map[int]struct{ page, first, rows int }{1: {1, 60, 25}, 3: {3, 10, 10}, 65536: {3, 10, 10}} {
		v := browserView{Page: asked}
		rows, total, err := ledgerPage(&v, read)
		if err != nil || total != 60 || v.Page != want.page || len(rows) != want.rows || rows[0] != want.first {
			t.Errorf("page %d: %d %v %d %v", asked, v.Page, rows, total, err)
		}
	}
	v := browserView{Page: 9}
	if rows, total, err := ledgerPage(&v, func(state.AuditQuery) ([]int, int, error) { return nil, 0, nil }); err != nil || total != 0 || len(rows) != 0 || v.Page != 1 {
		t.Error("empty ledger", v.Page, rows, total, err)
	}
}

func TestFullLedgerIsNamedAtSignIn(t *testing.T) {
	if evidenceProblem(state.ErrLedgerFull) == evidenceProblem(errors.New("other")) || !strings.Contains(evidenceProblem(state.ErrLedgerFull), "voll") {
		t.Fatal("reason hidden")
	}
}
