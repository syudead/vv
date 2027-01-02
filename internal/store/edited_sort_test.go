package store

import (
	"context"
	"testing"

	"github.com/syudead/vv/internal/domain"
)

// An edit moves the video, and the groups that hold it, to the front of every list in edited order.
func TestEditMovesVideoAndItsGroupsFirstInEditedOrder(t *testing.T) {
	db, ids := itemsFixture(t)
	ctx := context.Background()
	edited := ids[fixturePath("/media/pair/p1.mp4")]
	pair := groupIDOf(t, db, fixturePath("/media/pair"))
	outer := createGroup(t, db, "outer", domain.GroupAdd{
		VideoIDs: []int64{ids[fixturePath("/media/solo.mp4")]}, GroupIDs: []int64{pair},
	})
	smart := newSmartFolder(t, db, "all", domain.SmartRule{Q: "p"}, domain.SortEditedDesc, 0)
	refreshCollections(t, db)

	if _, _, err := db.Tags().AttachTagByName(ctx, []int64{edited}, "piano"); err != nil {
		t.Fatal(err)
	}

	query := domain.VideoQuery{Sort: domain.SortEditedDesc, Limit: domain.MaxLimit}
	library, err := db.Library().ListLibrary(ctx, owner, query)
	if err != nil {
		t.Fatal(err)
	}
	if first := library.Items[0].Group; first == nil || first.ID != outer {
		t.Errorf("library = %v, want the outer group first", itemNames(library.Items))
	}
	group, err := db.Library().GroupItems(ctx, owner, outer, "", domain.MaxLimit, query)
	if err != nil {
		t.Fatal(err)
	}
	if first := group.Items[0].Group; first == nil || first.ID != pair {
		t.Errorf("group items = %+v, want the nested group first", group.Items)
	}
	if got := pageIDs(t, db, query); got[0] != edited {
		t.Errorf("first video = %d, want %d", got[0], edited)
	}
	if _, items := smartFolderPages(t, db, owner, smart, domain.MaxLimit); items[0].Group == nil || items[0].Group.ID != outer {
		t.Errorf("smart folder = %v, want the outer group first", itemNames(items))
	}
}
