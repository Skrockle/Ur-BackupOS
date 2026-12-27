package state

import (
	"context"
	"testing"
)

func TestSourcesListsNamesInOrder(t *testing.T) {
	s, _ := testStore(t)
	for _, id := range []string{"b", "a"} {
		if err := s.CreateSource(context.Background(), Source{ID: id, Kind: "linux"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Sources(context.Background())
	if err != nil || len(got) != 2 || got[0].ID != "a" || got[1].Kind != "linux" {
		t.Fatal(got, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Sources(context.Background()); err == nil {
		t.Fatal("closed store answered")
	}
}
