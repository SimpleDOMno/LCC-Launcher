package launcher

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseTutorialProgress(t *testing.T) {
	p := ParseTutorialProgress([]byte(`{"chapters":{"basics":"2026-11-12T22:10:00","care":"2026-11-12T22:20:00","bogus":"x"},"complete":true}`))
	if p.Done() != 2 || !p.IsDone("basics") || p.IsDone("bogus") {
		t.Fatalf("parse: %+v", p)
	}
	if p.Complete() {
		t.Fatal("the file's own complete flag must not be trusted")
	}
	for _, bad := range []string{``, `not json`, `[]`, `{"chapters":5}`, `{"chapters":{"basics":3}}`} {
		if q := ParseTutorialProgress([]byte(bad)); q.Done() > 1 {
			t.Errorf("%q: %+v", bad, q)
		}
	}
	all := ParseTutorialProgress([]byte(`{"chapters":{"basics":"a","care":"b","curses":"c","town":"d"}}`))
	if !all.Complete() || all.Done() != 4 {
		t.Fatalf("all four: %+v", all)
	}
}

func TestGateLogic(t *testing.T) {
	none := ParseTutorialProgress(nil)
	g := TutorialGate(none, false)
	if !g.Locked || g.Done != 0 || g.Total != 4 {
		t.Fatalf("0/4: %+v", g)
	}
	three := ParseTutorialProgress([]byte(`{"chapters":{"basics":"a","care":"b","curses":"c"}}`))
	g = TutorialGate(three, false)
	if !g.Locked || g.Message("en") != "Finish the tutorial first (3/4 chapters done)" {
		t.Fatalf("3/4: %+v %q", g, g.Message("en"))
	}
	if !strings.Contains(g.Message("de"), "3/4") || g.Message("de") == g.Message("en") {
		t.Errorf("de message: %q", g.Message("de"))
	}
	if TutorialGate(three, true).Locked {
		t.Error("tutorial_override=1 must unlock")
	}
	four := ParseTutorialProgress([]byte(`{"chapters":{"basics":"a","care":"b","curses":"c","town":"d"}}`))
	if TutorialGate(four, false).Locked {
		t.Error("4/4 must unlock")
	}
}

func TestChapterListAndButtons(t *testing.T) {
	ch := TutorialChapters()
	if len(ch) != 4 || ch[0].ID != "basics" || ch[3].ID != "town" {
		t.Fatalf("%+v", ch)
	}
	p := ParseTutorialProgress(nil)
	if ButtonLabel(ch[0], p) != "Start chapter" {
		t.Error("fresh: Start chapter")
	}
	p = ParseTutorialProgress([]byte(`{"chapters":{"basics":"a"}}`))
	if ButtonLabel(ch[0], p) != "Repeat" || ButtonLabel(ch[1], p) != "Continue" {
		t.Errorf("1/4: %q %q", ButtonLabel(ch[0], p), ButtonLabel(ch[1], p))
	}
	for _, c := range ch {
		if c.Soon {
			t.Errorf("chapter %s is still marked coming soon", c.ID)
		}
	}
	if len(ChaptersComingSoon) != 0 || ButtonLabel(ch[2], p) != "Start chapter" || ButtonLabel(ch[3], p) != "Start chapter" {
		t.Errorf("curses/town are real chapters: %q %q", ButtonLabel(ch[2], p), ButtonLabel(ch[3], p))
	}
	// the placeholder mechanism still works for a future chapter
	old := ChaptersComingSoon
	ChaptersComingSoon = []string{"town"}
	soon := TutorialChapters()
	ChaptersComingSoon = old
	if !soon[3].Soon || ButtonLabel(soon[3], p) != "" {
		t.Error("a chapter listed in ChaptersComingSoon shows no button")
	}
	if p.NextChapter() != "care" {
		t.Errorf("next: %q", p.NextChapter())
	}
}

func TestTutorialArgs(t *testing.T) {
	if got := TutorialArgs("care"); !reflect.DeepEqual(got, []string{"--tutorial", "care"}) {
		t.Errorf("%v", got)
	}
	if got := TutorialArgs(""); !reflect.DeepEqual(got, []string{"--tutorial"}) {
		t.Errorf("%v", got)
	}
	if got := TutorialArgs("../../evil"); !reflect.DeepEqual(got, []string{"--tutorial"}) {
		t.Errorf("unknown chapter must not reach the command line: %v", got)
	}
	if !IsTutorialLaunch(TutorialArgs("basics")) || IsTutorialLaunch([]string{"--host"}) || IsTutorialLaunch(nil) {
		t.Error("IsTutorialLaunch")
	}
}

func TestMergeNeverLosesAnUnlock(t *testing.T) {
	local := Badges{"first_sale": "2026-11-12T10:00:00", "spotless": "2026-11-12T11:00:00"}
	server := Badges{"first_sale": "2026-11-10T09:00:00", "pawn_king": "2026-11-12T12:00:00", "coop_crew": ""}
	merged := local.Merge(server)
	for _, id := range []string{"first_sale", "spotless", "pawn_king", "coop_crew"} {
		if _, ok := merged[id]; !ok {
			t.Errorf("lost %s", id)
		}
	}
	if merged["first_sale"] != "2026-11-10T09:00:00" {
		t.Errorf("earlier time must stay: %q", merged["first_sale"])
	}
	if !reflect.DeepEqual(merged, server.Merge(local)) {
		t.Error("merge must be symmetric")
	}
	if len(Badges{}.Merge(nil)) != 0 || len(local.Merge(nil)) != 2 {
		t.Error("empty side")
	}
	a := ParseTutorialProgress([]byte(`{"chapters":{"basics":"2026-11-02"}}`))
	b := ParseTutorialProgress([]byte(`{"chapters":{"basics":"2026-11-05","care":"2026-11-06"}}`))
	m := a.Merge(b)
	if m.Done() != 2 || m.Chapters["basics"] != "2026-11-02" {
		t.Errorf("%+v", m)
	}
	if got := ParseBadges([]byte(`{"a":"x","b":true,"c":false,"d":3}`)); len(got) != 2 || got["b"] != "" {
		t.Errorf("legacy bool values: %v", got)
	}
}

func TestGameUserDirFollowsTheSandbox(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("APPDATA", tmp)
	t.Setenv("XDG_DATA_HOME", tmp)
	dir := GameUserDir()
	if !strings.HasPrefix(dir, tmp) || filepath.Base(dir) != "Hex & Haggle" {
		t.Fatalf("%s", dir)
	}
}

func TestSaveLocalProgressWritesOnlyWhenChanged(t *testing.T) {
	dir := t.TempDir()
	tp := ParseTutorialProgress([]byte(`{"chapters":{"basics":"a"}}`))
	b := Badges{"first_sale": "t"}
	if err := SaveLocalProgress(dir, tp, b); err != nil {
		t.Fatal(err)
	}
	st1, _ := os.Stat(AchievementsPath(dir))
	if err := SaveLocalProgress(dir, tp, b); err != nil {
		t.Fatal(err)
	}
	st2, _ := os.Stat(AchievementsPath(dir))
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Error("an unchanged file must not be rewritten")
	}
	lt, lb := LoadLocalProgress(dir)
	if !lt.IsDone("basics") || lb["first_sale"] != "t" {
		t.Errorf("%+v %+v", lt, lb)
	}
	var raw map[string]any
	data, _ := os.ReadFile(TutorialPath(dir))
	if json.Unmarshal(data, &raw) != nil || raw["complete"] != false {
		t.Errorf("file in the game's format: %s", data)
	}
}

// fakeProgressServer keeps one tester's progress and merges like the real server.
func fakeProgressServer(t *testing.T, stored *ServerProgress) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Friend-Key") != "k" {
			w.WriteHeader(401)
			return
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/friends/progress":
			var in struct {
				Tutorial     struct{ Chapters map[string]string } `json:"tutorial"`
				Achievements map[string]string                    `json:"achievements"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if stored.Achievements == nil {
				stored.Achievements = map[string]string{}
			}
			if stored.Tutorial.Chapters == nil {
				stored.Tutorial.Chapters = map[string]string{}
			}
			stored.Achievements = mergeTimes(stored.Achievements, in.Achievements)
			stored.Tutorial.Chapters = mergeTimes(stored.Tutorial.Chapters, in.Tutorial.Chapters)
			_ = json.NewEncoder(w).Encode(stored)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/friends/progress/"):
			_ = json.NewEncoder(w).Encode(stored)
		default:
			w.WriteHeader(404)
		}
	}))
}

func TestSyncProgressRestoresOnANewPC(t *testing.T) {
	stored := &ServerProgress{}
	stored.Tutorial.Chapters = map[string]string{"basics": "2026-11-01T10:00:00", "care": "2026-11-01T11:00:00"}
	stored.Achievements = map[string]string{"first_sale": "2026-11-01T10:30:00", "haggle_hero": "2026-11-01T10:40:00"}
	srv := fakeProgressServer(t, stored)
	defer srv.Close()
	c := &SocialClient{BaseURL: srv.URL, FriendKey: "k", TesterID: "HH-AAAA"}
	dir := t.TempDir() // a fresh PC: no files
	tp, b, err := SyncProgress(context.Background(), c, dir, true)
	if err != nil || tp.Done() != 2 || len(b) != 2 {
		t.Fatalf("%v %+v %v", err, tp, b)
	}
	lt, lb := LoadLocalProgress(dir)
	if lt.Done() != 2 || lb["haggle_hero"] == "" {
		t.Fatalf("not written back: %+v %+v", lt, lb)
	}
}

func TestSyncProgressUploadsLocalAndKeepsBoth(t *testing.T) {
	stored := &ServerProgress{}
	stored.Achievements = map[string]string{"pawn_king": "2026-11-01T10:30:00"}
	srv := fakeProgressServer(t, stored)
	defer srv.Close()
	dir := t.TempDir()
	_ = SaveLocalProgress(dir, ParseTutorialProgress(nil), Badges{"first_sale": "2026-11-12T10:00:00"})
	c := &SocialClient{BaseURL: srv.URL, FriendKey: "k", TesterID: "HH-AAAA"}
	_, b, err := SyncProgress(context.Background(), c, dir, true)
	if err != nil || len(b) != 2 {
		t.Fatalf("%v %v", err, b)
	}
	if stored.Achievements["first_sale"] == "" {
		t.Error("the local unlock was not uploaded")
	}
	// while the game runs, the files stay untouched
	dir2 := t.TempDir()
	_, _, _ = SyncProgress(context.Background(), c, dir2, false)
	if _, err := os.Stat(AchievementsPath(dir2)); err == nil {
		t.Error("files must not be written while the game runs")
	}
}

func TestSyncProgressOfflineKeepsLocal(t *testing.T) {
	dir := t.TempDir()
	_ = SaveLocalProgress(dir, ParseTutorialProgress([]byte(`{"chapters":{"basics":"a"}}`)), Badges{"first_sale": "t"})
	c := &SocialClient{BaseURL: "http://127.0.0.1:1", FriendKey: "k", TesterID: "HH-AAAA"}
	tp, b, err := SyncProgress(context.Background(), c, dir, true)
	if err == nil || tp.Done() != 1 || len(b) != 1 {
		t.Fatalf("offline must return local data and an error: %v %+v %v", err, tp, b)
	}
	old := httptest.NewServer(http.NotFoundHandler()) // an old server without the route
	defer old.Close()
	c.BaseURL = old.URL
	tp, _, err = SyncProgress(context.Background(), c, dir, true)
	if err == nil || tp.Done() != 1 {
		t.Fatalf("old server: %v %+v", err, tp)
	}
	if _, _, err := SyncProgress(context.Background(), nil, dir, true); err != nil {
		t.Error("no client = local only")
	}
}

func TestFetchProgressOfAFriend(t *testing.T) {
	stored := &ServerProgress{Nickname: "Bee"}
	stored.Achievements = map[string]string{"coop_crew": "2026-11-12T20:00:00"}
	srv := fakeProgressServer(t, stored)
	defer srv.Close()
	c := &SocialClient{BaseURL: srv.URL, FriendKey: "k", TesterID: "HH-AAAA"}
	sp, err := c.FetchProgress(context.Background(), "HH-BBBB")
	if err != nil || sp.Nickname != "Bee" || sp.Badges()["coop_crew"] == "" {
		t.Fatalf("%v %+v", err, sp)
	}
}

func TestBadgeCatalogMatchesServerList(t *testing.T) {
	cat := BadgeCatalog()
	if len(cat) != 17 {
		t.Fatalf("%d badges", len(cat))
	}
	server, err := os.ReadFile(filepath.Join("..", "..", "..", "tools", "server", "badges.json"))
	if err != nil {
		t.Skip("server list not in this checkout")
	}
	embedded, _ := badgeFS.ReadFile("badges/badges.json")
	var a, b any
	_ = json.Unmarshal(server, &a)
	_ = json.Unmarshal(embedded, &b)
	if !reflect.DeepEqual(a, b) {
		t.Error("launcher badges.json differs from tools/server/badges.json")
	}
	for _, c := range cat {
		colour, grey := BadgeImage(c.ID, false), BadgeImage(c.ID, true)
		if colour == nil || grey == nil || colour.Bounds().Dx() != 72 {
			t.Fatalf("icon %s", c.ID)
		}
	}
}

func TestBadgeGridHitTesting(t *testing.T) {
	g := LayoutBadgeGrid(100, 200, 760, 17)
	if len(g.Cells) != 17 {
		t.Fatal(len(g.Cells))
	}
	cols := (760 + BadgeGap) / (BadgeSize + BadgeGap)
	for i, r := range g.Cells {
		if r.W() != BadgeSize || r.H() != BadgeSize {
			t.Errorf("cell %d size", i)
		}
		if got := HitBadge(g.Cells, (r.L+r.R)/2, (r.T+r.B)/2); got != i {
			t.Errorf("centre of %d hit %d", i, got)
		}
		for j := i + 1; j < len(g.Cells); j++ {
			if r.Contains(g.Cells[j].L, g.Cells[j].T) {
				t.Errorf("cells %d and %d overlap", i, j)
			}
		}
	}
	if g.Cells[cols].T <= g.Cells[0].B || g.Cells[cols].L != 100 {
		t.Error("second row starts under the first")
	}
	// the gap between two cells and the area outside hit nothing
	if HitBadge(g.Cells, g.Cells[0].R+BadgeGap/2, g.Cells[0].T+5) != -1 || HitBadge(g.Cells, 0, 0) != -1 {
		t.Error("gap or outside must not hit")
	}
	narrow := LayoutBadgeGrid(0, 0, 10, 3)
	if len(narrow.Cells) != 3 || narrow.Cells[1].T <= narrow.Cells[0].T {
		t.Error("one column minimum")
	}
	if LayoutBadgeGrid(0, 0, 500, 0).Height != 0 {
		t.Error("empty grid")
	}
	if g.Height != 2*(BadgeSize+BadgeGap)-BadgeGap && cols < 17 {
		t.Errorf("height %d", g.Height)
	}
}

func TestProfileLayoutHasTheBadgeGridAndGrowsContent(t *testing.T) {
	view := Rect{40, 260, 848, 540}
	p := LayoutProfile(view, 0, 0, 0, 0)
	if len(p.Badges.Cells) != len(BadgeCatalog()) || p.BadgeHeader.Empty() {
		t.Fatalf("%+v", p.BadgeHeader)
	}
	if p.Badges.Cells[0].T < p.BadgeHeader.B || p.AddLabel.T < p.Badges.Cells[len(p.Badges.Cells)-1].B {
		t.Error("order: header, grid, then the add-friend field")
	}
	q := LayoutProfile(view, 30, 0, 0, 0)
	if q.Badges.Cells[0].T != p.Badges.Cells[0].T-30 {
		t.Error("the grid scrolls with the panel")
	}
}

func TestTutorialPanelLayout(t *testing.T) {
	panel := Rect{40, 206, 848, 556}
	l := LayoutTutorial(panel, 4)
	if len(l.Rows) != 4 || l.Bar.B > panel.B || l.Note.B > panel.B {
		t.Fatalf("does not fit: %+v", l)
	}
	ch := TutorialChapters()
	p := ParseTutorialProgress(nil)
	b0 := l.Rows[0].Button
	if got := l.HitTutorialButton(ch, p, (b0.L+b0.R)/2, (b0.T+b0.B)/2); got != 0 {
		t.Errorf("start button hit %d", got)
	}
	b2 := l.Rows[2].Button // curses is a real chapter now, so its button works
	if got := l.HitTutorialButton(ch, p, (b2.L+b2.R)/2, (b2.T+b2.B)/2); got != 2 {
		t.Errorf("chapter 3 button hit %d", got)
	}
	soon := []Chapter{ch[0], ch[1], {ID: "curses", Soon: true}, ch[3]} // a placeholder chapter has no button
	if got := l.HitTutorialButton(soon, p, (b2.L+b2.R)/2, (b2.T+b2.B)/2); got != -1 {
		t.Errorf("coming-soon row must not be clickable: %d", got)
	}
	if l.Why.L <= l.Rows[0].Row.R {
		t.Error("the explanation sits right of the list")
	}
	f := LayoutFriendBadges(888, 600, 17)
	if f.Box.T < 0 || f.Box.B > 600 || f.Grid.Cells[16].B > f.Box.B {
		t.Errorf("friend dialog does not fit: %+v", f.Box)
	}
}

func TestTutorialStringsComplete(t *testing.T) {
	for _, row := range tutorialTable {
		if len(row) != len(installTrOrder)+1 {
			t.Errorf("%q: %d columns", row[0], len(row))
			continue
		}
		for i, v := range row[1:] {
			if v == "" {
				t.Errorf("%q: empty %s", row[0], installTrOrder[i])
			}
			if strings.Count(v, "%d") != strings.Count(row[0], "%d") || strings.Count(v, "%s") != strings.Count(row[0], "%s") {
				t.Errorf("%q: %s has other verbs: %q", row[0], installTrOrder[i], v)
			}
		}
	}
	for _, l := range SupportedLauncherLanguages() {
		if l != "en" && len(tutorialIndex[l]) != len(tutorialTable) {
			t.Errorf("%s: %d of %d", l, len(tutorialIndex[l]), len(tutorialTable))
		}
	}
	// every badge name and description and every new UI string has a translation
	need := []string{"Tutorial", "Finish the tutorial first (%d/%d chapters done)", "Open tutorial", "Start chapter", "Continue", "Repeat",
		"Coming in 0.2.0", "Done %s", "%d of %d chapters done", "Badges", "%d of %d badges", "Unlocked %s", "Locked", "View badges",
		"Tutorial finished - PLAY is unlocked.", "Could not load badges.", "Loading badges..."}
	for _, c := range BadgeCatalog() {
		need = append(need, c.Name, c.Description)
	}
	for _, k := range need {
		if Tr("de", k) == k && k != "Tutorial" {
			t.Errorf("no German text for %q", k)
		}
		for _, l := range installTrOrder {
			if Tr(l, k) == "" {
				t.Errorf("%s %q", l, k)
			}
		}
	}
}

func TestConfigTutorialOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.cfg")
	if c, _ := LoadConfig(path); c.TutorialOverride {
		t.Fatal("off by default")
	}
	_ = os.WriteFile(path, []byte("[friends]\ntester_id=\"HH-AAAA\"\ntutorial_override=1\n"), 0o600)
	c, err := LoadConfig(path)
	if err != nil || !c.TutorialOverride {
		t.Fatalf("%v %+v", err, c)
	}
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	if again, _ := LoadConfig(path); !again.TutorialOverride {
		t.Error("the override must survive a config save")
	}
	c.TutorialOverride = false
	_ = SaveConfig(path, c)
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "tutorial_override") {
		t.Error("an unset override is not written")
	}
}

// T-1073: locked badges must stay readable on the dark panel: every opaque pixel is a mid-to-light grey, never near black.
func TestLockedBadgesAreReadableGrey(t *testing.T) {
	for _, c := range BadgeCatalog() {
		img := BadgeImage(c.ID, true)
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				p := img.NRGBAAt(x, y)
				if p.A == 0 {
					continue
				}
				if p.R != p.G || p.G != p.B || p.R < 96 {
					t.Fatalf("%s locked pixel %d,%d = %v (want grey >= 96)", c.ID, x, y, p)
				}
			}
		}
	}
}
