package csm

import (
	"encoding/json"
	"testing"

	"github.com/sivert-io/cs2-server-manager/src/internal/gamefiles"
	"github.com/sivert-io/cs2-server-manager/src/internal/gamefiles/vpktest"
)

const testItemsGame = `"items_game"
{
	"prefabs"
	{
		"melee" { "item_name" "#Knife" }
		"melee_unusual" { "prefab" "melee" "item_rarity" "ancient" }
		"odd_knife" { "prefab" "melee" }
	}
	"items"
	{
		"7" { "name" "weapon_ak47" "item_name" "#AK47" "item_rarity" "common" }
		"42" { "name" "weapon_knife" "prefab" "melee" "item_rarity" "default" }
		"59" { "name" "weapon_knife_t" "prefab" "melee" "item_rarity" "default" }
		"500" { "name" "weapon_bayonet" "prefab" "odd_knife" "item_name" "#Bayonet" }
		"507" { "name" "weapon_knife_karambit" "prefab" "melee_unusual" "item_name" "#Karambit" }
		"515" { "name" "weapon_knife_butterfly" "prefab" "melee_unusual" "item_name" "#Butterfly" }
	}
	"paint_kits"
	{
		"38" { "name" "aa_fade" "description_tag" "#Fade" }
	}
	"paint_kits_rarity" { "aa_fade" "rare" }
}`

const testEnglish = `"lang"
{
	"Tokens"
	{
		"Knife"		"Knife"
		"AK47"		"AK-47"
		"Bayonet"		"Bayonet"
		"Karambit"		"Karambit"
		"Butterfly"		"Butterfly Knife"
		"Fade"		"Fade"
	}
}`

func TestSkinsCatalogKnives(t *testing.T) {
	files := map[string][]byte{
		"scripts/items/items_game.txt": []byte(testItemsGame),
		"resource/csgo_english.txt":    []byte(testEnglish),
	}
	// The karambit has a finish but no picture of its own.
	for _, w := range []string{"weapon_ak47", "weapon_bayonet", "weapon_knife_butterfly", "weapon_knife_karambit"} {
		files[skinPreviews+w+"_aa_fade_light_png.vtex_c"] = []byte("x")
	}
	for _, w := range []string{"weapon_ak47", "weapon_knife", "weapon_knife_t", "weapon_bayonet", "weapon_knife_butterfly"} {
		files[gamefiles.BaseWeapons+w+"_png.vtex_c"] = []byte("x")
	}
	v, err := gamefiles.OpenVPK(vpktest.Write(t, t.TempDir(), files))
	if err != nil {
		t.Fatal(err)
	}
	data, err := buildSkinsCatalog("", "", v)
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Skins  []CatalogSkin   `json:"skins"`
		Knives json.RawMessage `json:"knives"`
	}
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Skins) != 4 {
		t.Errorf("skins: %+v", c.Skins)
	}
	var knives []map[string]any
	if err := json.Unmarshal(c.Knives, &knives); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(knives)
	want := `[{"defindex":500,"image":"weapon_bayonet.webp","rarity":null,"weapon":"weapon_bayonet","weaponName":"Bayonet"},` +
		`{"defindex":515,"image":"weapon_knife_butterfly.webp","rarity":"ancient","weapon":"weapon_knife_butterfly","weaponName":"Butterfly Knife"}]`
	if string(got) != want {
		t.Errorf("knives:\n got %s\nwant %s", got, want)
	}
}
