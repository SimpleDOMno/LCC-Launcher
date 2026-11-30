package launcher

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// T-1063: the 0.2.0 tutorial and badges, launcher side (docs/tech/launcher-progress.md).
// The game writes user://tutorial_progress.json ({"chapters": {id: finished_at}, "complete": bool}) and user://achievements.json
// ({badge id: unlocked_at}). The launcher reads them to gate PLAY, shows them, and mirrors them to the friends server.

// TutorialChapterIDs are the required chapters, in order (TutorialChapters.REQUIRED_IDS in the game).
var TutorialChapterIDs = []string{"basics", "care", "curses", "town"}

// ChaptersComingSoon are chapters the game still ships as placeholders. Empty since 0.2.0: all four chapters are real.
// A chapter listed here shows "Coming in 0.2.0" and offers no Start button.
var ChaptersComingSoon = []string{}

// Chapter is one row of the Tutorial panel.
type Chapter struct {
	ID    string
	Title string // English key for Tr
	Soon  bool
}

// TutorialChapters lists the chapters with their placeholder state.
func TutorialChapters() []Chapter {
	titles := map[string]string{"basics": "Shop basics", "care": "Care for stock", "curses": "Curses", "town": "Town"}
	out := make([]Chapter, 0, len(TutorialChapterIDs))
	for _, id := range TutorialChapterIDs {
		out = append(out, Chapter{ID: id, Title: titles[id], Soon: containsString(ChaptersComingSoon, id)})
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// TutorialProgress is the parsed tutorial_progress.json.
type TutorialProgress struct {
	Chapters map[string]string // chapter id -> finished time (only known ids)
}

// Complete is true when every required chapter is done (computed; the file's own "complete" flag is never trusted).
func (p TutorialProgress) Complete() bool { return p.Done() == len(TutorialChapterIDs) }

// Done counts finished chapters.
func (p TutorialProgress) Done() int {
	n := 0
	for _, id := range TutorialChapterIDs {
		if _, ok := p.Chapters[id]; ok {
			n++
		}
	}
	return n
}

// IsDone reports whether a chapter is finished.
func (p TutorialProgress) IsDone(id string) bool { _, ok := p.Chapters[id]; return ok }

// NextChapter is the first unfinished chapter that is playable now ("" when there is none).
func (p TutorialProgress) NextChapter() string {
	for _, c := range TutorialChapters() {
		if !p.IsDone(c.ID) && !c.Soon {
			return c.ID
		}
	}
	return ""
}

// ParseTutorialProgress reads the game's file; anything unreadable is an empty progress (0/4), never an error.
func ParseTutorialProgress(data []byte) TutorialProgress {
	p := TutorialProgress{Chapters: map[string]string{}}
	var raw struct {
		Chapters map[string]any `json:"chapters"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return p
	}
	for id, v := range raw.Chapters {
		if !containsString(TutorialChapterIDs, id) {
			continue
		}
		s, _ := v.(string)
		p.Chapters[id] = s
	}
	return p
}

// Marshal writes the file in the game's format.
func (p TutorialProgress) Marshal() []byte {
	data, _ := json.MarshalIndent(map[string]any{"chapters": p.Chapters, "complete": p.Complete()}, "", "  ")
	return data
}

// Merge unions two progresses; a finished chapter is never lost and the earlier finish time stays.
func (p TutorialProgress) Merge(o TutorialProgress) TutorialProgress {
	return TutorialProgress{Chapters: mergeTimes(p.Chapters, o.Chapters)}
}

// Badges maps badge id -> unlock time (the game's achievements.json).
type Badges map[string]string

// ParseBadges reads achievements.json: id -> time string (older writers used true). Unknown ids are kept so that nothing is
// dropped when the game is newer than the launcher; the grid only shows known ones.
func ParseBadges(data []byte) Badges {
	b := Badges{}
	var raw map[string]any
	if json.Unmarshal(data, &raw) != nil {
		return b
	}
	for id, v := range raw {
		switch t := v.(type) {
		case string:
			b[id] = t
		case bool:
			if t {
				b[id] = ""
			}
		}
	}
	return b
}

// Marshal writes the file in the game's format.
func (b Badges) Marshal() []byte {
	data, _ := json.MarshalIndent(map[string]string(b), "", "  ")
	return data
}

// Merge unions two badge sets; an unlock is never lost and the earlier time stays.
func (b Badges) Merge(o Badges) Badges { return Badges(mergeTimes(b, o)) }

// UnlockedCount counts the known badges that are unlocked.
func (b Badges) UnlockedCount() int {
	n := 0
	for _, c := range BadgeCatalog() {
		if _, ok := b[c.ID]; ok {
			n++
		}
	}
	return n
}

func mergeTimes(a, b map[string]string) map[string]string {
	out := make(map[string]string, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		have, ok := out[k]
		if !ok || (v != "" && (have == "" || v < have)) {
			out[k] = v
		}
	}
	return out
}

func sameTimes(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// ---- the PLAY gate ----

// Gate is the tutorial lock on PLAY, Host and Join.
type Gate struct {
	Locked bool
	Done   int
	Total  int
}

// TutorialGate locks play until every chapter is done; override is launcher.cfg tutorial_override=1 (QA only, no UI exposes it).
func TutorialGate(p TutorialProgress, override bool) Gate {
	g := Gate{Done: p.Done(), Total: len(TutorialChapterIDs)}
	g.Locked = !override && !p.Complete()
	return g
}

// Message is the text shown instead of PLAY, e.g. "Finish the tutorial first (3/4 chapters done)".
func (g Gate) Message(lang string) string {
	return sprintfTr(lang, "Finish the tutorial first (%d/%d chapters done)", g.Done, g.Total)
}

// TutorialArgs are the game arguments that start a chapter ("--friends-run" is added by the launcher for every launch).
// An empty or unknown chapter starts the tutorial at its first unfinished chapter.
func TutorialArgs(chapter string) []string {
	if containsString(TutorialChapterIDs, chapter) {
		return []string{"--tutorial", chapter}
	}
	return []string{"--tutorial"}
}

// IsTutorialLaunch is true for argument lists that start the tutorial (those are allowed while the gate is locked).
func IsTutorialLaunch(args []string) bool {
	return len(args) > 0 && args[0] == "--tutorial"
}

// ---- the game's user folder ----

// GameUserDir is the Godot user:// folder of "Hex & Haggle" (no custom user dir is set in project.godot; config/name decides).
func GameUserDir() string { return filepath.Dir(GameStatusPath()) }

// TutorialPath and AchievementsPath are the two files the launcher reads and mirrors.
func TutorialPath(dir string) string     { return filepath.Join(dir, "tutorial_progress.json") }
func AchievementsPath(dir string) string { return filepath.Join(dir, "achievements.json") }

// LoadLocalProgress reads both files from the game's user folder (missing files are empty).
func LoadLocalProgress(dir string) (TutorialProgress, Badges) {
	t, _ := os.ReadFile(TutorialPath(dir))
	a, _ := os.ReadFile(AchievementsPath(dir))
	return ParseTutorialProgress(t), ParseBadges(a)
}

// SaveLocalProgress writes a file only when its content changed (atomically), so a launcher with nothing new never touches the
// game's files. Call it only while the game is not running.
func SaveLocalProgress(dir string, t TutorialProgress, b Badges) error {
	oldT, oldB := LoadLocalProgress(dir)
	if !sameTimes(oldT.Chapters, t.Chapters) {
		if err := writeAtomic(TutorialPath(dir), t.Marshal()); err != nil {
			return err
		}
	}
	if !sameTimes(oldB, b) {
		if err := writeAtomic(AchievementsPath(dir), b.Marshal()); err != nil {
			return err
		}
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".launcher.tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SortedBadgeIDs lists the ids of a badge set in a stable order (tests, uploads).
func SortedBadgeIDs(b Badges) []string {
	ids := make([]string, 0, len(b))
	for id := range b {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// DateOf shortens an ISO time to its date ("2026-11-12T22:11:00" -> "2026-11-12").
func DateOf(t string) string {
	if i := strings.IndexAny(t, "T "); i > 0 {
		return t[:i]
	}
	return t
}

// tutorialIndex is tutorialTable by language (same column order as installTrOrder).
var tutorialIndex = func() map[string]map[string]string {
	m := map[string]map[string]string{}
	for _, row := range tutorialTable {
		for i, lang := range installTrOrder {
			if i+1 < len(row) {
				if m[lang] == nil {
					m[lang] = map[string]string{}
				}
				m[lang][row[0]] = row[i+1]
			}
		}
	}
	return m
}()

// sprintfTr translates the format string and fills it in.
func sprintfTr(lang, format string, args ...any) string {
	return fmt.Sprintf(Tr(lang, format), args...)
}
