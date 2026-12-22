package settings

// FeatureIDs is the registry of client features from docs/api-v1.md. The
// server accepts any ID, so that it can switch features of newer clients; the
// CLI uses the list to catch typos.
var FeatureIDs = []string{
	"orbit.badges",
	"orbit.client_mark",
	"orbit.backup",
	"ai",
	"ai.telegram_replacement",
	"links.cleaner",
	"math.currency",
	"pillstack.exchange_rates",
	"player.online_lyrics",
	"plugins",
	"proxy.ping",
	"speech.vosk",
	"updater",
	"app_icons",
	"backup.ayu_import",
	"backup.local",
	"camera.camerax",
	"chats.cross_account_forward",
	"chats.translate_before_send",
	"chats.user_lookup",
	"crash.reports",
	"feed",
	"ghost.own_last_seen",
	"glyph",
	"holidays",
	"icon_packs",
	"math.inline",
	"nowplaying",
	"pillstack",
	"player",
	"privacy.bot_accounts",
	"speech.system_stt",
}
