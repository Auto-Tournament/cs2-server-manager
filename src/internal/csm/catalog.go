package csm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/sivert-io/cs2-server-manager/src/internal/gamefiles"
)

// Catalogs are the lists the platform reads (host.asset set "catalog"), built
// from the master install and kept on this host, never in the repository.
var Catalogs = map[string]func(csgoDir, masterDir string, v *gamefiles.VPK) ([]byte, error){
	MapsManifestFile:  buildMapsCatalog,
	SkinsManifestFile: buildSkinsCatalog,
}

var catalogMu sync.Mutex

// CurrentGameDir is the CS2 install servers run now: on an instance host the
// current game version (games/current), which master-install lags behind; else master-install.
func CurrentGameDir() string {
	if InstancesExist() {
		if m, err := NewInstanceManager(); err == nil {
			return m.CurrentGame()
		}
	}
	return filepath.Join("/home", ConfiguredCS2User(), "master-install")
}

// catalogFormat goes up whenever a catalogue gains or changes fields, so a
// host that updates csm rebuilds its cached catalogues once instead of
// serving the old ones until the next CS2 update. 2: skins.json lists agents.
// 3: skins.json lists knives without a finish.
const catalogFormat = 3

// Catalog returns maps.json or skins.json for the master install, rebuilt
// only when pak01 changed (a CS2 update) or catalogFormat did, and otherwise
// read from the cache.
func Catalog(name string) ([]byte, error) {
	build, ok := Catalogs[name]
	if !ok {
		return nil, fmt.Errorf("no catalog %q", name)
	}
	masterDir := CurrentGameDir()
	csgoDir := filepath.Join(masterDir, "game", "csgo")
	pak := filepath.Join(csgoDir, "pak01_dir.vpk")
	fi, err := os.Stat(pak)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("f%d-%d-%d", catalogFormat, fi.Size(), fi.ModTime().UnixNano())
	dir := filepath.Join(HostAgentPaths().Dir, "catalog")
	cached := filepath.Join(dir, name)

	catalogMu.Lock()
	defer catalogMu.Unlock()
	if k, err := os.ReadFile(cached + ".key"); err == nil && string(k) == key {
		if data, err := os.ReadFile(cached); err == nil {
			return data, nil
		}
	}
	v, err := gamefiles.OpenVPK(pak)
	if err != nil {
		return nil, err
	}
	data, err := build(csgoDir, masterDir, v)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err == nil {
		_ = os.WriteFile(cached, data, 0o644)
		_ = os.WriteFile(cached+".key", []byte(key), 0o644)
	}
	return data, nil
}

func jsonIndent(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return buf.Bytes(), err
}

// buildMapsCatalog is maps.json, with the screenshots and icons pak01 has.
func buildMapsCatalog(csgoDir, masterDir string, v *gamefiles.VPK) ([]byte, error) {
	in := mapManifestInput{Now: time.Now()}
	if entries, err := os.ReadDir(filepath.Join(csgoDir, "maps")); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				in.MapVPKs = append(in.MapVPKs, e.Name())
			}
		}
	}
	for _, p := range v.List(thumbnailVPKFolder, "_png.vtex_c") {
		in.ImageFiles = append(in.ImageFiles, strings.TrimSuffix(filepath.Base(p), "_png.vtex_c")+".webp")
	}
	for _, p := range v.List(mapIconVPKPrefix, ".vsvg_c") {
		id := strings.TrimSuffix(strings.TrimPrefix(p, mapIconVPKPrefix), ".vsvg_c")
		in.ImageFiles = append(in.ImageFiles, id+MapIconSuffix)
	}
	if gm, err := v.Read("gamemodes.txt"); err == nil {
		if ad, err := ParseActiveDutyMaps(string(gm)); err == nil {
			in.ActiveDuty = ad
		}
	}
	if b, err := os.ReadFile(filepath.Join(csgoDir, "steam.inf")); err == nil {
		in.PatchVer = parsePatchVersion(string(b))
	}
	if b, err := os.ReadFile(filepath.Join(masterDir, "steamapps", "appmanifest_730.acf")); err == nil {
		in.BuildID = parseBuildID(string(b))
	}
	m := buildMapsManifest(in)
	if len(m.Maps) == 0 {
		return nil, fmt.Errorf("no maps in %s", csgoDir)
	}
	return jsonIndent(m)
}

// CatalogSkin is one entry of skins.json: a weapon finish and its preview pictures.
type CatalogSkin struct {
	Weapon       string  `json:"weapon"`
	WeaponName   *string `json:"weaponName"`
	PaintKit     int     `json:"paintKit"`
	PaintKitName string  `json:"paintKitName"`
	Name         *string `json:"name"`
	Rarity       *string `json:"rarity"`
	Image        string  `json:"image"`
	ImageMedium  string  `json:"imageMedium,omitempty"`
	ImageHeavy   string  `json:"imageHeavy,omitempty"`
}

const skinPreviews = "panorama/images/econ/default_generated/"

// CatalogKnife is a knife without a finish ("Butterfly Knife"). It has no
// paint kit, so it is listed apart from the skins.
type CatalogKnife struct {
	Weapon     string  `json:"weapon"`
	WeaponName *string `json:"weaponName"`
	Defindex   int     `json:"defindex"`
	Rarity     *string `json:"rarity"`
	Image      string  `json:"image"` // skins sets: weapon_knife_butterfly.webp
}

// catalogKnives lists the knives players can own: the ones with at least one
// finish in skins, which leaves out the default and the game mode knives.
func catalogKnives(items []*kvNode, skins []CatalogSkin, v *gamefiles.VPK, inherited func(*kvNode, string) string, tr func(string) *string) []CatalogKnife {
	painted := map[string]bool{}
	for _, s := range skins {
		if s.Weapon == "weapon_bayonet" || strings.HasPrefix(s.Weapon, "weapon_knife_") {
			painted[s.Weapon] = true
		}
	}
	knives := []CatalogKnife{}
	for _, it := range items {
		name := it.child("name")
		id, err := strconv.Atoi(it.Key)
		if name == nil || err != nil || !painted[name.Value] {
			continue
		}
		if _, ok := v.CRC(gamefiles.BaseWeapons + name.Value + "_png.vtex_c"); !ok {
			continue // no picture to show
		}
		painted[name.Value] = false // one entry per knife
		k := CatalogKnife{Weapon: name.Value, WeaponName: tr(inherited(it, "item_name")), Defindex: id, Image: name.Value + ".webp"}
		if r := inherited(it, "item_rarity"); r != "" {
			k.Rarity = &r
		}
		knives = append(knives, k)
	}
	sort.Slice(knives, func(i, j int) bool { return knives[i].Weapon < knives[j].Weapon })
	return knives
}

// CatalogAgent is one agent in skins.json: a player model a player can pick for one side.
type CatalogAgent struct {
	Defindex int     `json:"defindex"`
	Item     string  `json:"item"` // customplayer_ctm_fbi_variantb
	Name     *string `json:"name"`
	Rarity   *string `json:"rarity"`
	Team     int     `json:"team"`  // 2 = T, 3 = CT
	Model    string  `json:"model"` // ctm_fbi/ctm_fbi_variantb, under agents/models/
	Image    string  `json:"image"` // agents set: customplayer_ctm_fbi_variantb.webp
}

const agentPreviews = "panorama/images/econ/characters/"

// catalogAgents lists the agents players can own: items on the
// customplayertradable prefab with a side, a model and a preview. The
// default map-based models are left out.
func catalogAgents(items []*kvNode, v *gamefiles.VPK, value func(*kvNode, string) string, tr func(string) *string) []CatalogAgent {
	have := map[string]bool{}
	for _, p := range v.List(agentPreviews, "_png.vtex_c") {
		have[p] = true
	}
	var agents []CatalogAgent
	for _, it := range items {
		id, err := strconv.Atoi(it.Key)
		if !it.IsBlock || err != nil || !slices.Contains(strings.Fields(strings.ToLower(value(it, "prefab"))), "customplayertradable") {
			continue
		}
		team := 0
		if classes := it.child("used_by_classes"); classes != nil && classes.IsBlock {
			for _, c := range classes.Children {
				switch strings.ToLower(c.Key) {
				case "terrorists":
					team = 2
				case "counter-terrorists":
					team = 3
				}
			}
		}
		model, ok := strings.CutPrefix(value(it, "model_player"), "agents/models/")
		model = strings.TrimSuffix(model, ".vmdl")
		stem := path.Base(value(it, "image_inventory"))
		if team == 0 || !ok || model == "" || stem == "." || !have[agentPreviews+stem+"_png.vtex_c"] {
			continue
		}
		a := CatalogAgent{Defindex: id, Item: value(it, "name"), Name: tr(value(it, "item_name")), Team: team, Model: model, Image: stem + ".webp"}
		if r := value(it, "item_rarity"); r != "" {
			a.Rarity = &r
		}
		agents = append(agents, a)
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i].Defindex < agents[j].Defindex })
	return agents
}

var englishLine = regexp.MustCompile(`(?m)^\s*"([^"]+)"\s+"((?:[^"\\]|\\.)*)"`)

// gameText decodes a game text file: UTF-8 (BOM optional) or UTF-16LE with a BOM.
func gameText(b []byte) string {
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		u := make([]uint16, (len(b)-2)/2)
		for i := range u {
			u[i] = uint16(b[2+2*i]) | uint16(b[3+2*i])<<8
		}
		return string(utf16.Decode(u))
	}
	return strings.TrimPrefix(string(b), "\ufeff")
}

// buildSkinsCatalog is skins.json: every finish with a preview, named from
// items_game.txt and csgo_english.txt, the knives without a finish, and the
// agents players can pick.
func buildSkinsCatalog(_, _ string, v *gamefiles.VPK) ([]byte, error) {
	raw, err := v.Read("scripts/items/items_game.txt")
	if err != nil {
		return nil, err
	}
	nodes, err := parseKeyValues(gameText(raw))
	if err != nil {
		return nil, fmt.Errorf("items_game.txt: %w", err)
	}
	root := findKV(nodes, func(n *kvNode) bool { return strings.EqualFold(n.Key, "items_game") })
	if root == nil {
		return nil, fmt.Errorf("items_game.txt has no items_game block")
	}
	english := map[string]string{}
	if b, err := v.Read("resource/csgo_english.txt"); err == nil {
		for _, m := range englishLine.FindAllStringSubmatch(gameText(b), -1) {
			if _, ok := english[strings.ToLower(m[1])]; !ok {
				english[strings.ToLower(m[1])] = m[2]
			}
		}
	}
	tr := func(token string) *string {
		if token == "" {
			return nil
		}
		if s, ok := english[strings.ToLower(strings.TrimPrefix(token, "#"))]; ok {
			return &s
		}
		return &token
	}
	blocks := func(key string) []*kvNode {
		var out []*kvNode
		for _, c := range root.Children {
			if c.IsBlock && strings.EqualFold(c.Key, key) {
				out = append(out, c)
			}
		}
		return out
	}
	value := func(n *kvNode, key string) string {
		if c := n.child(key); c != nil && !c.IsBlock {
			return c.Value
		}
		return ""
	}

	type kit struct {
		id        int
		name, tag string
	}
	kits := map[string]kit{}
	for _, b := range blocks("paint_kits") {
		for _, pk := range b.Children {
			id, err := strconv.Atoi(pk.Key)
			if name := value(pk, "name"); pk.IsBlock && name != "" && err == nil {
				kits[strings.ToLower(name)] = kit{id, name, value(pk, "description_tag")}
			}
		}
	}
	rarity := map[string]string{}
	for _, b := range blocks("paint_kits_rarity") {
		for _, r := range b.Children {
			rarity[strings.ToLower(r.Key)] = r.Value
		}
	}
	prefabs := map[string]*kvNode{}
	for _, b := range blocks("prefabs") {
		for _, pf := range b.Children {
			if pf.IsBlock {
				prefabs[strings.ToLower(pf.Key)] = pf
			}
		}
	}
	// inherited is an item's value for key: its own, or the one from its prefabs.
	var lookup func(n *kvNode, key string, depth int) string
	lookup = func(n *kvNode, key string, depth int) string {
		if own := value(n, key); own != "" || depth > 8 {
			return own
		}
		for _, parent := range strings.Fields(value(n, "prefab")) {
			if pf, ok := prefabs[strings.ToLower(parent)]; ok {
				if found := lookup(pf, key, depth+1); found != "" {
					return found
				}
			}
		}
		return ""
	}
	inherited := func(n *kvNode, key string) string { return lookup(n, key, 0) }
	type weapon struct {
		name    string
		display *string
	}
	weapons := map[string]weapon{}
	var items []*kvNode
	for _, b := range blocks("items") {
		items = append(items, b.Children...)
		for _, it := range b.Children {
			if name := value(it, "name"); it.IsBlock && name != "" {
				weapons[strings.ToLower(name)] = weapon{name, tr(inherited(it, "item_name"))}
			}
		}
	}
	classes := make([]string, 0, len(weapons))
	for _, w := range weapons {
		classes = append(classes, w.name)
	}
	sort.Slice(classes, func(i, j int) bool { return len(classes[i]) > len(classes[j]) })

	have := map[string]bool{}
	for _, p := range v.List(skinPreviews, "_png.vtex_c") {
		have[p] = true
	}
	var skins []CatalogSkin
	for _, p := range v.List(skinPreviews, "_light_png.vtex_c") {
		stem := strings.TrimSuffix(strings.TrimPrefix(p, skinPreviews), "_light_png.vtex_c")
		var cls string
		var k kit
		for _, c := range classes {
			if rest, ok := strings.CutPrefix(stem, c+"_"); ok {
				if found, ok := kits[strings.ToLower(rest)]; ok {
					cls, k = c, found
					break
				}
			}
		}
		if cls == "" {
			continue // pets and other previews with no paint kit
		}
		w := weapons[strings.ToLower(cls)]
		s := CatalogSkin{Weapon: w.name, WeaponName: w.display, PaintKit: k.id, PaintKitName: k.name, Name: tr(k.tag), Image: stem + ".webp"}
		if r, ok := rarity[strings.ToLower(k.name)]; ok {
			s.Rarity = &r
		}
		if have[skinPreviews+stem+"_medium_png.vtex_c"] {
			s.ImageMedium = stem + "_medium.webp"
		}
		if have[skinPreviews+stem+"_heavy_png.vtex_c"] {
			s.ImageHeavy = stem + "_heavy.webp"
		}
		skins = append(skins, s)
	}
	if len(skins) == 0 {
		return nil, fmt.Errorf("no skins matched a paint kit")
	}
	sort.Slice(skins, func(i, j int) bool {
		if skins[i].Weapon != skins[j].Weapon {
			return skins[i].Weapon < skins[j].Weapon
		}
		return skins[i].PaintKit < skins[j].PaintKit
	})
	return jsonIndent(map[string]any{
		"skins":  skins,
		"knives": catalogKnives(items, skins, v, inherited, tr),
		"agents": catalogAgents(items, v, value, tr),
	})
}
