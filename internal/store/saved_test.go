package store

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func savedWeb(url, title string) api.SavedItem {
	return api.SavedItem{Kind: api.SavedKindWeb, URL: url, Host: "example.com", Title: title, Tags: []string{}}
}

func TestSavedLibraryNoneMode(t *testing.T) {
	ctx := context.Background()
	st := open(t, t.TempDir())
	defer st.Close()

	trip, err := st.CreateSavedCollection(ctx, OwnerID, "Tokyo trip", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateSavedCollection(ctx, OwnerID, "tokyo TRIP", 0); !errors.Is(err, ErrDuplicateCollection) {
		t.Fatalf("duplicate collection err = %v", err)
	}
	food, err := st.CreateSavedCollection(ctx, OwnerID, "Food", 0)
	if err != nil {
		t.Fatal(err)
	}

	a, created, err := st.SaveItem(ctx, OwnerID, "example.com/a", savedWeb("https://example.com/a", "A"))
	if err != nil || !created || len(a.CollectionIDs) != 0 {
		t.Fatalf("save a = %+v created=%v err=%v", a, created, err)
	}
	// Saving the same identity again is idempotent and only adds collections.
	again := savedWeb("https://www.example.com/a#x", "Changed title")
	again.CollectionIDs = []int64{trip.ID}
	a2, created, err := st.SaveItem(ctx, OwnerID, "example.com/a", again)
	if err != nil || created || a2.ID != a.ID || a2.Title != "A" || !slices.Equal(a2.CollectionIDs, []int64{trip.ID}) {
		t.Fatalf("duplicate save = %+v created=%v err=%v", a2, created, err)
	}
	if _, _, err := st.SaveItem(ctx, OwnerID, "example.com/b", api.SavedItem{Kind: api.SavedKindWeb, URL: "https://example.com/b", CollectionIDs: []int64{9999}}); !errors.Is(err, ErrUnknownCollection) {
		t.Fatalf("unknown collection err = %v", err)
	}

	// One item shared between two collections, with notes and tags.
	notes, tags, colls := "Book ahead", []string{"ramen", "Lunch"}, []int64{trip.ID, food.ID}
	upd, err := st.UpdateSavedItem(ctx, OwnerID, a.ID, api.SavedUpdate{Notes: &notes, Tags: &tags, CollectionIDs: &colls})
	if err != nil || upd.Notes != notes || !slices.Equal(upd.Tags, tags) || !slices.Equal(upd.CollectionIDs, colls) {
		t.Fatalf("update = %+v err=%v", upd, err)
	}
	refs, err := st.LookupSaved(ctx, OwnerID, []string{"example.com/a", "example.com/missing"})
	if err != nil || len(refs) != 1 || refs["example.com/a"].ID != a.ID || !refs["example.com/a"].Annotated {
		t.Fatalf("lookup = %+v err=%v", refs, err)
	}

	// Removing a collection keeps its items.
	if err := st.DeleteSavedCollection(ctx, OwnerID, trip.ID); err != nil {
		t.Fatal(err)
	}
	lib, err := st.SavedLibrary(ctx, OwnerID)
	if err != nil || len(lib.Items) != 1 || len(lib.Collections) != 1 || !slices.Equal(lib.Items[0].CollectionIDs, []int64{food.ID}) {
		t.Fatalf("library after collection delete = %+v err=%v", lib, err)
	}
	if err := st.DeleteSavedItem(ctx, OwnerID, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSavedItem(ctx, OwnerID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v", err)
	}
	var n int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM saved_memberships`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("memberships left after delete = %d err=%v", n, err)
	}
}

func TestSavedLibraryKeyModeCutoverEncryptionAndDeletion(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	legacy := open(t, dir)

	canaryURL := "https://canary-saved-page.example/hidden"
	canaryTitle := "CanarySavedTitle"
	canaryNotes := "CanarySavedNotes"
	canaryTag := "canarysavedtag"
	canaryCollection := "CanarySavedCollection"

	coll, err := legacy.CreateSavedCollection(ctx, OwnerID, canaryCollection, 0)
	if err != nil {
		t.Fatal(err)
	}
	it := savedWeb(canaryURL, canaryTitle)
	it.Notes, it.Tags, it.CollectionIDs = canaryNotes, []string{canaryTag}, []int64{coll.ID}
	kept, _, err := legacy.SaveItem(ctx, OwnerID, "canary-saved-page.example/hidden", it)
	if err != nil {
		t.Fatal(err)
	}
	gone, _, err := legacy.SaveItem(ctx, OwnerID, "deleted.example", savedWeb("https://deleted.example", "Deleted"))
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.DeleteSavedItem(ctx, OwnerID, gone.ID); err != nil {
		t.Fatal(err)
	}
	legacy.Close()

	st, boot, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey})
	if err != nil {
		t.Fatal(err)
	}
	if !boot.MigratedFromLegacy {
		t.Fatalf("expected legacy migration: %+v", boot)
	}
	lib, err := st.SavedLibrary(ctx, OwnerID)
	if err != nil || len(lib.Items) != 1 || len(lib.Collections) != 1 {
		t.Fatalf("migrated library = %+v err=%v", lib, err)
	}
	got := lib.Items[0]
	if got.ID != kept.ID || got.Title != canaryTitle || got.Notes != canaryNotes || !slices.Equal(got.Tags, []string{canaryTag}) ||
		!slices.Equal(got.CollectionIDs, []int64{coll.ID}) || lib.Collections[0].Name != canaryCollection {
		t.Fatalf("migrated item = %+v collections=%+v", got, lib.Collections)
	}
	// Deleted legacy ids are never reused.
	next, _, err := st.SaveItem(ctx, OwnerID, "next.example", savedWeb("https://next.example", "Next"))
	if err != nil || next.ID <= gone.ID {
		t.Fatalf("new id %d must follow deleted legacy id %d (err=%v)", next.ID, gone.ID, err)
	}

	// A second profile cannot see or touch the owner's items.
	member := createMember(t, st)
	if lib, err := st.SavedLibrary(ctx, member); err != nil || len(lib.Items) != 0 || len(lib.Collections) != 0 {
		t.Fatalf("member library = %+v err=%v", lib, err)
	}
	if err := st.DeleteSavedItem(ctx, member, kept.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("member deleted owner item: %v", err)
	}
	if _, err := st.UpdateSavedItem(ctx, member, kept.ID, api.SavedUpdate{Notes: new(string)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("member edited owner item: %v", err)
	}
	if _, _, err := st.SaveItem(ctx, member, "x.example", api.SavedItem{Kind: api.SavedKindWeb, URL: "https://x.example", CollectionIDs: []int64{coll.ID}}); !errors.Is(err, ErrUnknownCollection) {
		t.Fatalf("member used owner collection: %v", err)
	}
	if refs, err := st.LookupSaved(ctx, member, []string{"canary-saved-page.example/hidden"}); err != nil || len(refs) != 0 {
		t.Fatalf("member lookup = %+v err=%v", refs, err)
	}
	memberItem, _, err := st.SaveItem(ctx, member, "member.example", savedWeb("https://member.example", "MemberTitle"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateSavedCollection(ctx, member, canaryCollection, 0); err != nil {
		t.Fatalf("collection names are per profile: %v", err)
	}

	// Deleting a profile deletes its library.
	if err := st.DeleteProfile(ctx, member); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM saved_items WHERE id = ? OR user_id = ?`, memberItem.ID, member).Scan(&n); err != nil || n != 0 {
		t.Fatalf("member rows left = %d err=%v", n, err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM saved_collections WHERE user_id = ?`, member).Scan(&n); err != nil || n != 0 {
		t.Fatalf("member collections left = %d err=%v", n, err)
	}
	st.Close()

	// Nothing the owner saved is readable at rest in key mode.
	scanDirForCanaries(t, dir, []string{canaryURL, "canary-saved-page", canaryTitle, canaryNotes, canaryTag, canaryCollection, "MemberTitle"})
}

// createMember adds a key-mode member profile directly (tests only).
func createMember(t *testing.T, st *Store) int64 {
	t.Helper()
	ctx := context.Background()
	token, _, err := st.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.RedeemClaim(ctx, "invite", token)
	if err != nil {
		t.Fatal(err)
	}
	return res.UserID
}
