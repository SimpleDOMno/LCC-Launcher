package launcher

import (
	"fmt"
	"strings"
)

// T-1119 (owner run 2026-11-18: "when I start play it starts online version and then we have no choice in our launcher
// to start offline game"): the launcher offers Solo (offline) and Co-op, remembers the last choice in launcher.cfg
// (play_mode=solo|coop) and passes it to the game (--solo / --coop). Solo is the default and starts the installed game
// even when the update server cannot be reached; co-op still needs the latest version (friends must match).

const (
	PlayModeSolo = "solo"
	PlayModeCoop = "coop"
)

// NormalizePlayMode maps anything but "coop" to solo (an empty or unknown launcher.cfg value plays offline).
func NormalizePlayMode(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), PlayModeCoop) {
		return PlayModeCoop
	}
	return PlayModeSolo
}

// PlayModeArgs is the game command line tail for the Play button.
func PlayModeArgs(mode string) []string {
	if NormalizePlayMode(mode) == PlayModeCoop {
		return []string{"--coop"}
	}
	return []string{"--solo"}
}

// TwoPlayerWorldsOn is the switch of the 2-player online world (T-1337, owner 2026-11-29: "Cut the 2 players version (tun of
// as a swithch for now)"). Off: the launcher offers and sends 4 only, and an old coop_players=2 in launcher.cfg is read as 4.
// The 2-player code stays; docs/production/pre-release-checks.md "Decide before release" lists the switch.
const TwoPlayerWorldsOn = false

// allCoopPlayerCounts is every online co-op world size the launcher knows (T-1220b). Add a number here to offer more
// (ShopWorldConfig allows up to 16 players).
var allCoopPlayerCounts = []int{2, 4}

// CoopPlayerCounts is the list of online co-op world sizes the launcher offers now (one chip each).
var CoopPlayerCounts = offeredCoopPlayerCounts(TwoPlayerWorldsOn)

// offeredCoopPlayerCounts is allCoopPlayerCounts without 2 unless the 2-player world is switched on.
func offeredCoopPlayerCounts(twoOn bool) []int {
	out := []int{}
	for _, n := range allCoopPlayerCounts {
		if n == 2 && !twoOn {
			continue
		}
		out = append(out, n)
	}
	return out
}

// DefaultCoopPlayers is used when launcher.cfg has no (valid) coop_players.
const DefaultCoopPlayers = 4

// NormalizeCoopPlayers maps the online co-op size to one of CoopPlayerCounts (T-1220); anything else is the default.
func NormalizeCoopPlayers(players int) int {
	for _, n := range CoopPlayerCounts {
		if n == players {
			return n
		}
	}
	return DefaultCoopPlayers
}

// playerCountTexts is the chip label per language; %d is the player count.
var playerCountTexts = map[string]string{
	"en": "%d players", "de": "%d Spieler", "fr": "%d joueurs", "es": "%d jugadores", "pt-BR": "%d jogadores",
	"ja": "%d人", "ko": "%d명", "zh-CN": "%d名玩家", "ru": "%d игрока",
}

// PlayerCountLabel is the chip label for a count in a launcher language, English when unknown.
func PlayerCountLabel(code string, players int) string {
	format, ok := playerCountTexts[code]
	if !ok {
		format = playerCountTexts["en"]
	}
	return fmt.Sprintf(format, players)
}

// PlayModeArgsFor is PlayModeArgs plus the co-op world size: co-op starts the online world with --players=N, N one of
// CoopPlayerCounts (T-1220; 4 since T-1337).
// Solo is exactly PlayModeArgs("solo") = --solo, untouched.
func PlayModeArgsFor(mode string, players int) []string {
	if NormalizePlayMode(mode) == PlayModeCoop {
		return []string{"--coop", fmt.Sprintf("--players=%d", NormalizeCoopPlayers(players))}
	}
	return PlayModeArgs(mode)
}

// AllowsOfflineStart reports whether a launch with these game arguments may start the installed build without the
// update server: only a solo launch (a co-op, host, join or tutorial launch keeps the play-latest rule).
func AllowsOfflineStart(args []string) bool {
	for _, a := range args {
		if a == "--solo" {
			return true
		}
	}
	return false
}

// PlayModeText is the copy of the mode chooser above the Play button.
type PlayModeText struct {
	Solo, Coop, SoloHint, CoopHint, OfflineStart string
}

var playModeTexts = map[string]PlayModeText{
	"en":    {"Solo (offline)", "Co-op (online)", "Plays offline. No network needed.", "Friends can join your shop.", "No connection: starting your installed version offline."},
	"de":    {"Solo (offline)", "Koop (online)", "Spielt offline. Kein Netzwerk nötig.", "Freunde können deinem Laden beitreten.", "Keine Verbindung: deine installierte Version startet offline."},
	"fr":    {"Solo (hors ligne)", "Coop (en ligne)", "Joue hors ligne. Aucun réseau nécessaire.", "Tes amis peuvent rejoindre ta boutique.", "Pas de connexion : ta version installée démarre hors ligne."},
	"es":    {"Solo (sin conexión)", "Cooperativo (en línea)", "Juega sin conexión. No hace falta red.", "Tus amigos pueden unirse a tu tienda.", "Sin conexión: se inicia tu versión instalada sin conexión."},
	"pt-BR": {"Solo (offline)", "Cooperativo (online)", "Joga offline. Não precisa de rede.", "Seus amigos podem entrar na sua loja.", "Sem conexão: iniciando sua versão instalada offline."},
	"ja":    {"ソロ（オフライン）", "協力（オンライン）", "オフラインで遊べます。ネット接続は不要です。", "フレンドがお店に参加できます。", "接続できません。インストール済みのバージョンをオフラインで起動します。"},
	"ko":    {"솔로 (오프라인)", "협동 (온라인)", "오프라인으로 플레이해요. 네트워크가 필요 없어요.", "친구들이 가게에 참여할 수 있어요.", "연결이 없어요. 설치된 버전을 오프라인으로 시작해요."},
	"zh-CN": {"单人（离线）", "合作（在线）", "离线游玩，无需联网。", "好友可以加入你的店铺。", "无法连接：正在离线启动已安装的版本。"},
	"ru":    {"Соло (офлайн)", "Кооператив (онлайн)", "Игра офлайн. Сеть не нужна.", "Друзья могут зайти в твою лавку.", "Нет соединения: запускаем установленную версию офлайн."},
}

// PlayModeTextFor returns the mode chooser copy for a launcher language, English when unknown.
func PlayModeTextFor(code string) PlayModeText {
	if text, ok := playModeTexts[code]; ok {
		return text
	}
	return playModeTexts["en"]
}
