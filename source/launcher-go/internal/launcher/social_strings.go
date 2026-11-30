package launcher

// SocialText holds the social UI strings (T-993). Only English exists so far; every launcher language falls back to it
// because the main LauncherText table is positional and its shipped translations are not touched here.
type SocialText struct {
	Profile, Players, Chat, Close, NicknameLabel, Save, Saving, Saved, Invite, Invited, Starting                                                                                                                                    string
	NoPlayers, ChatHint, Send, ChatLoggedBanner, InviteTitle, Accept, Decline, Online                                                                                                                                               string
	AddFriend, RemoveFriend, Mute, Unmute, Block, Unblock, Report, ReportPrompt, ReportSent, FriendsHeader, OthersHeader, JoinFreeSlot, YourSlotJoin, FullWait, SlotReserved, BotSlot                                               string
	FriendRequestTitle, AddByID, AddByIDHint, SendRequest, RequestSent, RequestsHeader, NoRequests, FriendsOnly, FriendsOnlyRefused, MutedHeader, BlockedHeader, NoneYet, Offline, Cancel, FriendNow, NoFriends, Muted              string
	QueueFull, QueueCancel, Sessions, Home, WaitQueue, WaitButton, WaitPos, ServerFull, NoSessions, Join, FreeSlot, ReservedFor, HostOf, WaitInfo, NoSlot, SlotTaken, InGame, Hosting, Idle, YouAre, NoMessages, NeedKey, CloseGame string
}

// Owner 2026-11-26: kids (10 and 14) could not tell inviting to a game from adding a friend: "Invite to play" vs "Add friend".
var socialEN = SocialText{
	Profile: "Profile", Players: "Invite to play", Chat: "Chat", Close: "Close", NicknameLabel: "Your nickname",
	Save: "Save", Saving: "Saving...", Saved: "Nickname saved", Invite: "Invite to play", Invited: "Invited to play", Starting: "Starting game...",
	NoPlayers: "Nobody else is online right now.", ChatHint: "Type a message and press Enter", Send: "Send",
	ChatLoggedBanner: "Chat is saved on the test server to improve the game (testing builds only)",
	InviteTitle:      "%s invites you to play", Accept: "Accept", Decline: "Decline", Online: "Invite to play",
	QueueFull: "The server is full - you will be connected automatically when a slot is free (position %d)", QueueCancel: "Cancel", Sessions: "Sessions", Home: "Play", WaitQueue: "Wait queue", WaitButton: "Wait for my turn",
	WaitPos: "Waiting for a free player slot - position %d", ServerFull: "The server is full - all 4 games are running", NoSessions: "No games are running right now.",
	Join: "Join", FreeSlot: "free", ReservedFor: "reserved for %s", HostOf: "%s's game", SlotTaken: "Your slot was given to another player - choose Wait for my turn", NoSlot: "No free slot left - choose Wait for my turn", WaitInfo: "Get a place in the next free player slot of any game. You are connected automatically.",
	InGame: "in game", Hosting: "hosting", Idle: "online", YouAre: "You are %s", NoMessages: "No messages yet.",
	NeedKey: "Waiting for tester registration...", CloseGame: "Hex & Haggle is already running on this PC. Only one game at a time (fault code " + OneInstanceFaultCode + "): close it first.", // T-1333
}

func init() {
	socialEN.AddFriend, socialEN.RemoveFriend, socialEN.Mute, socialEN.Unmute = "Add friend", "Remove friend", "Mute", "Unmute"
	socialEN.Block, socialEN.Unblock, socialEN.Report = "Block", "Unblock", "Report message"
	socialEN.ReportPrompt, socialEN.ReportSent = "Why are you reporting this message? (short reason)", "Report sent. Thank you."
	socialEN.FriendsHeader, socialEN.OthersHeader = "Friends", "Other testers online"
	socialEN.JoinFreeSlot, socialEN.YourSlotJoin, socialEN.FullWait = "Join free slot", "Your slot - join", "Full - wait for my turn"
	socialEN.SlotReserved = "Slot reserved"
	socialEN.BotSlot = "BOT" // T-1324: a bot the shop's manager hired into a free slot (red, joinable: the bot leaves for you)
	socialEN.FriendRequestTitle = "%s wants to be your friend"
	socialEN.AddByID, socialEN.AddByIDHint, socialEN.SendRequest = "Add friend", "Their tester ID, e.g. HH-ABCD", "Add friend"
	socialEN.RequestSent, socialEN.RequestsHeader, socialEN.NoRequests = "Friend request sent", "Friend requests", "No open friend requests."
	socialEN.FriendsOnly = "Only friends can invite me / join my game"
	socialEN.FriendsOnlyRefused = "This player only plays with friends - use Add friend first."
	socialEN.MutedHeader, socialEN.BlockedHeader, socialEN.NoneYet = "Muted players", "Blocked players", "Nobody."
	socialEN.Offline, socialEN.Cancel, socialEN.FriendNow = "offline", "Cancel", "You and %s are friends now"
	socialEN.NoFriends, socialEN.Muted = "No friends yet - use Add friend next to a tester.", "muted"
}

func SocialTextForLanguage(code string) SocialText { return socialEN }
