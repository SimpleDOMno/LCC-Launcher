package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"
)

// T-1305 (0.3.16 S1, owner 2026-11-25): Co-op starts a world ON the server. The launcher asks the session manager
// (POST /friends/world/request on the friends server, or on world_url from launcher.cfg) for this player's world: a NEW one
// owned by the player, or the player's existing world (restarted from its save when it was stopped; a save older than the
// server's retention time is gone, so the player gets a new world). It polls GET /friends/world while the world starts,
// then starts the game with --join {"type":"server","session":<world>,"endpoints":[...]}. A server without worlds (404)
// keeps the old Co-op: the game hosts on this PC (listen server). Solo and the tutorial never call any of this.

// WorldReply is the session manager's answer.
type WorldReply struct {
	Status       string          `json:"status"` // starting | ready | full | world_full | stopped | none | unknown_world | error
	World        string          `json:"world"`
	Owner        string          `json:"owner"`
	Session      json.RawMessage `json:"session"` // the --join spec when ready
	RetrySeconds int             `json:"retry_seconds"`
	MaxWorlds    int             `json:"max_worlds"`
	Reason       string          `json:"reason"`
}

var (
	// ErrNoWorldServer: the server runs no worlds (404): use the listen-server Co-op on this PC.
	ErrNoWorldServer = errors.New("the server runs no online worlds")
	// ErrServerFull: every world slot of the server is in use.
	ErrServerFull = errors.New("the server is full")
	// ErrWorldFull: the player's world has no free player slot.
	ErrWorldFull = errors.New("your world is full")
	// ErrWorldStart: the world did not come up in time or could not be started.
	ErrWorldStart = errors.New("the online world could not be started")
)

// RequestWorld asks for my world (players = 2 or 4; fresh = always a new world).
func (c *SocialClient) RequestWorld(ctx context.Context, players int, fresh bool) (WorldReply, error) {
	var r WorldReply
	body := map[string]any{"tester_id": c.TesterID, "players": NormalizeCoopPlayers(players)}
	if fresh {
		body["fresh"] = true
	}
	err := c.do(ctx, "POST", "/friends/world/request", nil, body, &r)
	return r, worldRequestError(err)
}

// JoinWorld asks to play in a friend's world by id (it is started from its save when stopped).
func (c *SocialClient) JoinWorld(ctx context.Context, world string) (WorldReply, error) {
	var r WorldReply
	err := c.do(ctx, "POST", "/friends/world/request", nil, map[string]any{"tester_id": c.TesterID, "world": world}, &r)
	return r, worldError(err)
}

// WorldStatus polls my world.
func (c *SocialClient) WorldStatus(ctx context.Context) (WorldReply, error) {
	var r WorldReply
	err := c.do(ctx, "GET", "/friends/world", url.Values{"tester_id": {c.TesterID}}, nil, &r)
	return r, worldError(err)
}

func worldError(err error) error {
	var api *APIError
	if errors.As(err, &api) && api.Status == 404 {
		return ErrNoWorldServer
	}
	return err
}

// worldRequestError (T-1311): my own world request found no world service at the configured URL, so Co-op falls back to the
// PC host as T-1305 does for 404: 404 (a server without worlds), 405/501 (something without the world API answers that URL:
// the Funnel's file site answered 501 before the /friends/world route existed), 502/503/504 (the service behind the proxy is
// down) and a network error (no server reachable, or no answer within the request timeout). Before, all but 404 ended Co-op
// with "could not be started". A cancelled launcher (context.Canceled) stays an error. JoinWorld (a friend's world by id) keeps
// worldError: there is no PC-host fallback for joining someone else's world.
func worldRequestError(err error) error {
	if err == nil {
		return nil
	}
	var api *APIError
	if errors.As(err, &api) {
		switch api.Status {
		case 404, 405, 501, 502, 503, 504:
			return ErrNoWorldServer
		}
		return err
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	var urlErr *url.Error
	var netErr net.Error
	if errors.As(err, &urlErr) || errors.As(err, &netErr) {
		return ErrNoWorldServer
	}
	return err
}

// WorldFlow runs request -> poll while starting -> the join spec.
type WorldFlow struct {
	Client   *SocialClient
	Interval time.Duration // poll interval while the world starts (default 2 s)
	Timeout  time.Duration // give up after this (default 4 min: a cold world start on the server takes 15-60 s)
	OnState  func(WorldReply)
}

// Run returns the --join spec of my ready world, or ErrNoWorldServer / ErrServerFull / ErrWorldFull / ErrWorldStart.
func (f WorldFlow) Run(ctx context.Context, players int, fresh bool) (json.RawMessage, error) {
	interval, timeout := f.Interval, f.Timeout
	if interval <= 0 {
		interval = 2 * time.Second
	}
	if timeout <= 0 {
		timeout = 4 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	r, err := f.Client.RequestWorld(ctx, players, fresh)
	for {
		if err != nil {
			return nil, err
		}
		if f.OnState != nil {
			f.OnState(r)
		}
		switch r.Status {
		case "ready":
			if len(r.Session) == 0 || string(r.Session) == "null" || !strings.Contains(string(r.Session), "endpoints") {
				return nil, ErrWorldStart
			}
			return r.Session, nil
		case "full":
			return nil, ErrServerFull
		case "world_full":
			return nil, ErrWorldFull
		case "starting":
		case "stopped", "none":
			// the world exited between two polls (or a start failed): ask again once, it restarts from its save
			r, err = f.Client.RequestWorld(ctx, players, false)
			if err != nil {
				return nil, err
			}
			if r.Status != "starting" && r.Status != "ready" {
				return nil, ErrWorldStart
			}
			continue
		default:
			return nil, ErrWorldStart
		}
		if time.Now().After(deadline) {
			return nil, ErrWorldStart
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(interval):
		}
		r, err = f.Client.WorldStatus(ctx)
	}
}

// WorldText is the launcher copy for the server-world start (9 launcher languages).
type WorldText struct{ Starting, Full, WorldFull, Failed string }

var worldTexts = map[string]WorldText{
	"en":    {"Starting your online world on the server…", "The server is full. Try again in a few minutes.", "Your online world is full.", "Your online world could not be started. Try again."},
	"de":    {"Deine Online-Welt startet auf dem Server…", "Der Server ist voll. Versuch es in ein paar Minuten noch einmal.", "Deine Online-Welt ist voll.", "Deine Online-Welt konnte nicht gestartet werden. Versuch es noch einmal."},
	"fr":    {"Ton monde en ligne démarre sur le serveur…", "Le serveur est plein. Réessaie dans quelques minutes.", "Ton monde en ligne est plein.", "Ton monde en ligne n'a pas pu démarrer. Réessaie."},
	"es":    {"Tu mundo en línea se está iniciando en el servidor…", "El servidor está lleno. Inténtalo de nuevo en unos minutos.", "Tu mundo en línea está lleno.", "No se pudo iniciar tu mundo en línea. Inténtalo de nuevo."},
	"pt-BR": {"Seu mundo online está iniciando no servidor…", "O servidor está cheio. Tente de novo em alguns minutos.", "Seu mundo online está cheio.", "Não foi possível iniciar seu mundo online. Tente de novo."},
	"ja":    {"サーバーでオンラインワールドを起動しています…", "サーバーが満員です。数分後にもう一度お試しください。", "オンラインワールドが満員です。", "オンラインワールドを起動できませんでした。もう一度お試しください。"},
	"ko":    {"서버에서 온라인 월드를 시작하는 중…", "서버가 가득 찼습니다. 몇 분 후에 다시 시도하세요.", "온라인 월드가 가득 찼습니다.", "온라인 월드를 시작하지 못했습니다. 다시 시도하세요."},
	"zh-CN": {"正在服务器上启动你的在线世界…", "服务器已满，请几分钟后再试。", "你的在线世界已满。", "无法启动你的在线世界，请重试。"},
	"ru":    {"Ваш онлайн-мир запускается на сервере…", "Сервер заполнен. Попробуйте через несколько минут.", "Ваш онлайн-мир заполнен.", "Не удалось запустить ваш онлайн-мир. Попробуйте ещё раз."},
}

// WorldTextFor returns the copy for a launcher language (English when unknown).
func WorldTextFor(lang string) WorldText {
	if t, ok := worldTexts[lang]; ok {
		return t
	}
	return worldTexts["en"]
}

// Message maps a WorldFlow error to the player's text.
func (t WorldText) Message(err error) string {
	switch {
	case errors.Is(err, ErrServerFull):
		return t.Full
	case errors.Is(err, ErrWorldFull):
		return t.WorldFull
	default:
		return t.Failed
	}
}

// The co-op host switch (owner 2026-11-25), one setting in launcher.cfg (coop_host) that the game also gets (--coop-host).
const (
	CoopHostServer  = "server" // default ON: the world runs on the configured server
	CoopHostPC      = "pc"     // the old co-op hosted on the player's PC: kept, OFF by default
	DefaultCoopHost = CoopHostServer
)

// NormalizeCoopHost maps anything but "pc" to the default "server".
func NormalizeCoopHost(v string) string {
	if strings.EqualFold(strings.TrimSpace(v), CoopHostPC) {
		return CoopHostPC
	}
	return DefaultCoopHost
}

// CoopOnServer reports whether Co-op asks the server for a world (coop_host=server, the default).
func (c Config) CoopOnServer() bool {
	return NormalizeCoopHost(c.CoopHost) == CoopHostServer
}

// CoopHostArg is the game argument of the switch (the game asks the server itself for in-game co-op starts).
func CoopHostArg(host string) string { return "--coop-host=" + NormalizeCoopHost(host) }

// WorldBaseURL is where the session manager answers (launcher.cfg world_url; default = base_url). Another server (our own
// servers later, or after the Steam release) is one line in launcher.cfg or a new default here, never code.
func (c Config) WorldBaseURL() string {
	if strings.TrimSpace(c.WorldURL) != "" {
		return strings.TrimSpace(c.WorldURL)
	}
	return c.BaseURL
}
