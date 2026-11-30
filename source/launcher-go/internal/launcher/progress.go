package launcher

import (
	"context"
	"net/url"
)

// T-1063: mirrors tutorial progress and badges to the friends server (POST /friends/progress, GET /friends/progress/<id>).
// Old servers answer 404 for these routes; callers treat any error as "offline" and keep the local files.

// ServerProgress is the server's view of one tester.
type ServerProgress struct {
	TesterID string `json:"tester_id"`
	Nickname string `json:"nickname"`
	Tutorial struct {
		Chapters   map[string]string `json:"chapters"`
		Complete   bool              `json:"complete"`
		ChapterIDs []string          `json:"chapter_ids"`
	} `json:"tutorial"`
	Achievements map[string]string `json:"achievements"`
	Ignored      []string          `json:"ignored"`
	XP           PlayerXP          `json:"xp"` // T-1085: level and XP (zero from an older server)
}

// Progress converts the server tutorial part.
func (s ServerProgress) Progress() TutorialProgress {
	p := TutorialProgress{Chapters: map[string]string{}}
	for id, t := range s.Tutorial.Chapters {
		if containsString(TutorialChapterIDs, id) {
			p.Chapters[id] = t
		}
	}
	return p
}

// Badges converts the server badge part.
func (s ServerProgress) Badges() Badges {
	b := Badges{}
	for id, t := range s.Achievements {
		b[id] = t
	}
	return b
}

// PushProgress uploads my progress and returns the merged copy the server now holds.
func (c *SocialClient) PushProgress(ctx context.Context, t TutorialProgress, b Badges) (ServerProgress, error) {
	return c.PushProgressXP(ctx, t, b, PlayerXP{})
}

// PushProgressXP is PushProgress plus the player's level (T-1085); a zero PlayerXP is left out of the body.
func (c *SocialClient) PushProgressXP(ctx context.Context, t TutorialProgress, b Badges, xp PlayerXP) (ServerProgress, error) {
	var out ServerProgress
	body := map[string]any{
		"tester_id":    c.TesterID,
		"tutorial":     map[string]any{"chapters": t.Chapters, "complete": t.Complete()},
		"achievements": map[string]string(b),
	}
	if xp.Level > 0 {
		body["xp"] = map[string]int{"level": xp.Level, "xp": xp.XP}
	}
	err := c.do(ctx, "POST", "/friends/progress", nil, body, &out)
	return out, err
}

// FetchProgress reads the tutorial progress and badges of any tester (my own, or a friend's profile).
func (c *SocialClient) FetchProgress(ctx context.Context, testerID string) (ServerProgress, error) {
	var out ServerProgress
	err := c.do(ctx, "GET", "/friends/progress/"+url.PathEscape(testerID), url.Values{"tester_id": {c.TesterID}}, nil, &out)
	return out, err
}

// SyncProgress is the whole sync: read the game's files, upload, merge the server copy back. The files are only written
// when the merge brought something new (a reinstall on a new PC gets its badges and chapters back) and only when writeLocal
// is true (never while the game runs). The merged result is returned even when the upload failed (then only the local data).
func SyncProgress(ctx context.Context, c *SocialClient, dir string, writeLocal bool) (TutorialProgress, Badges, error) {
	t, b := LoadLocalProgress(dir)
	if c == nil {
		return t, b, nil
	}
	reply, err := c.PushProgressXP(ctx, t, b, LoadLocalXP(dir))
	if err != nil {
		return t, b, err
	}
	t, b = t.Merge(reply.Progress()), b.Merge(reply.Badges())
	if writeLocal {
		if werr := SaveLocalProgress(dir, t, b); werr != nil {
			return t, b, werr
		}
	}
	return t, b, nil
}
