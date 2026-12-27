package shopcatalog

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"qqtang/internal/game/itemcatalog"
)

func TestLocalScoreCardCatalogue(t *testing.T) {
	root := os.Getenv("QQT_AI_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("requires local item and commodity registries")
	}
	v, items, err := itemcatalog.LoadItemRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	cv, commodities, err := itemcatalog.LoadCommodityRegistry(root)
	if err != nil || cv != v {
		t.Fatalf("catalogue versions %d, %d: %v", v, cv, err)
	}
	catalog, err := NewCatalog(v, items, commodities, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, factor := range []int{10, 100, 1000} {
		id := uint32(30100 + i)
		p, ok := catalog.Lookup(id)
		if !ok || uint32(p.ItemID) != id || p.Quantity != 1 || p.Type != 0x202 || p.Name != fmt.Sprintf("%d倍积分卡", factor) || p.SugarPrice != 1000 {
			t.Fatalf("x%d card mismatch %+v", factor, p)
		}
		original, ok := catalog.Lookup(uint32(1283 + i))
		if !ok || int(original.ItemID) != 1283+i {
			t.Fatal("original catalogue item changed")
		}
	}
	if err = ValidateCommodityINI(filepath.Join(root, "config", "Commodity.ini"), v, items, commodities, 0); err != nil {
		t.Fatal(err)
	}
}
