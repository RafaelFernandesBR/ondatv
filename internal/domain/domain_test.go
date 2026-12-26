package domain

import "testing"

func TestValidItemID(t *testing.T) {
	valid := []string{"1", "100", "9001.mp4", "a1b2c3d4e5f60708", "php_nested", "ep-1.mkv"}
	for _, id := range valid {
		if !ValidItemID(id) {
			t.Errorf("ValidItemID(%q) = false, want true", id)
		}
	}
	invalid := []string{
		"", ".", "..", "../x", "a..b", "9001.", "a/b", "a\\b",
		"100?x=1", "100#frag", "%2e%2e%2f", "100\r\n", "100 200", "-bad", ".hidden", "a@b", "\x00",
	}
	for _, id := range invalid {
		if ValidItemID(id) {
			t.Errorf("ValidItemID(%q) = true, want false", id)
		}
	}
}

func TestSortEpisodes(t *testing.T) {
	eps := []Episode{
		{ID: "u1", Number: 0, Title: "Unnumbered A"},
		{ID: "e3", Number: 3, Title: "Ep 3"},
		{ID: "u2", Number: -1, Title: "Unnumbered B"},
		{ID: "e1", Number: 1, Title: "Ep 1"},
		{ID: "e2", Number: 2, Title: "Ep 2"},
	}
	SortEpisodes(eps)
	want := []string{"e1", "e2", "e3", "u1", "u2"}
	for i, id := range want {
		if eps[i].ID != id {
			t.Fatalf("eps[%d].ID = %q, want %q (all=%+v)", i, eps[i].ID, id, eps)
		}
	}
}
