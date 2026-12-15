package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreSaveListPruneDelete(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	srcIPA := filepath.Join(t.TempDir(), "sample.ipa")
	if err := os.WriteFile(srcIPA, []byte("fake-ipa-payload-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	var ids []string
	for i := 0; i < 4; i++ {
		rel, _, err := st.SaveRelease(srcIPA, Release{
			ID:           NewReleaseID(baseTime.Add(time.Duration(i)*time.Minute), "abc1234"),
			App:          "demo",
			DisplayName:  "Demo",
			BundleID:     "com.example.demo",
			ShortVersion: "1.0",
			BuildVersion: string(rune('1' + i)),
			CreatedAt:    baseTime.Add(time.Duration(i) * time.Minute),
		})
		if err != nil {
			t.Fatalf("SaveRelease %d failed: %v", i, err)
		}
		if rel.SizeBytes != int64(len("fake-ipa-payload-bytes")) || rel.SHA256 == "" {
			t.Fatalf("expected size and sha256 populated: %+v", rel)
		}
		ids = append(ids, rel.ID)
	}

	releases, err := st.ListReleases("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(releases) != 4 || releases[0].ID != ids[3] {
		t.Fatalf("expected 4 releases newest-first, got %d (first=%s)", len(releases), releases[0].ID)
	}

	pruned, err := st.Prune("demo", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(pruned) != 2 {
		t.Fatalf("expected 2 pruned releases, got %v", pruned)
	}

	remaining, err := st.ListReleases("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 2 || remaining[0].ID != ids[3] || remaining[1].ID != ids[2] {
		t.Fatalf("unexpected remaining releases: %+v", remaining)
	}

	if err := st.DeleteRelease("demo", ids[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetRelease("demo", ids[2]); err == nil {
		t.Fatalf("expected deleted release to be missing")
	}

	if _, err := st.ReleaseDir("../escape", "id"); err == nil {
		t.Fatalf("expected slug path traversal rejection")
	}
	if _, err := st.ReleaseDir("demo", "../escape"); err == nil {
		t.Fatalf("expected release id path traversal rejection")
	}
}
