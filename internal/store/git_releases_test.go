package store

import (
	"database/sql"
	"errors"
	"testing"
)

func TestGitReleasesStore(t *testing.T) {
	st := openTestStore(t)
	mk := func(commit, kind, archive string, ts int64) GitRelease {
		t.Helper()
		r, err := st.CreateGitRelease(GitRelease{SiteID: 7, Commit: commit, Branch: "main", Kind: kind, Archive: archive, Size: 1234, CreatedAt: ts})
		if err != nil {
			t.Fatalf("CreateGitRelease: %v", err)
		}
		if r.ID == 0 {
			t.Fatalf("release id not assigned: %+v", r)
		}
		return r
	}
	first := mk("aaa1111", "deploy", "release-1.tar.gz", 100)
	mk("bbb2222", "before_deploy", "release-2.tar.gz", 200)
	mk("ccc3333", "deploy", "release-3.tar.gz", 300)
	// A release for a different site must not leak into this site's list.
	if _, err := st.CreateGitRelease(GitRelease{SiteID: 9, Commit: "zzz", Kind: "deploy", Archive: "other.tar.gz"}); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListGitReleases(7)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Commit != "ccc3333" || list[2].Commit != "aaa1111" {
		t.Fatalf("ListGitReleases order/count wrong: %+v", list)
	}
	got, err := st.GitReleaseByID(first.ID, 7)
	if err != nil || got.Archive != "release-1.tar.gz" || got.Size != 1234 {
		t.Fatalf("GitReleaseByID wrong: %+v, %v", got, err)
	}
	if _, err := st.GitReleaseByID(first.ID, 9); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("release should be scoped to its site, got err=%v", err)
	}
	if err := st.DeleteGitRelease(first.ID); err != nil {
		t.Fatal(err)
	}
	list, _ = st.ListGitReleases(7)
	if len(list) != 2 {
		t.Errorf("release not deleted: %+v", list)
	}
}
