// Command tgrelay is a Telegram bot that forwards messages between chats.
//
// Every message in a source chat can be forwarded or copied to one or more
// target chats, optionally filtered by keywords. Rules are kept in a JSON file
// and are set either from the inline menu (/settings) or with commands.
//
// The bot only sees chats it has been added to. In groups it also needs
// privacy mode turned off, or admin rights, to see more than commands.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

const helpText = `Mình chuyển tiếp tin nhắn giữa các chat Telegram.

Chuẩn bị
1. Thêm bot vào chat nguồn và mọi chat đích.
2. Với group: phải tắt privacy mode trong @BotFather (/setprivacy, chọn bot,
   Disable) hoặc thêm bot làm admin, nếu không bot chỉ thấy lệnh.
3. Gõ /id trong mỗi chat để lấy chat id. Chat id là số, group private cũng có
   id số bình thường (thường bắt đầu bằng -100). Trong forum topic, /id in
   thêm topic id để giới hạn nguồn hoặc chọn topic đích.

Lệnh
/settings            mở menu cấu hình
/relay <target>      chuyển mọi tin ở chat này sang <target>
/relay <src> <dst>   chuyển từ <src> sang <dst>
/unrelay             ngừng chuyển tiếp chat này
/unrelay <target>    ngừng chuyển sang <target>
/fwd [target]        chuyển tiếp tin đang reply
/list                xem toàn bộ cấu hình
/id                  in chat id
/help                trợ giúp

Album ảnh được chuyển nguyên bộ. Forum topic được hỗ trợ: lọc theo topic
nguồn và gửi vào topic đích. Nội dung được bảo vệ thì không chuyển được.`

func main() {
	defaultConfig := os.Getenv("CONFIG_PATH")
	if defaultConfig == "" {
		defaultConfig = "relays.json"
	}
	configPath := flag.String("config", defaultConfig, "path to the relay config file (default $CONFIG_PATH)")
	flag.Parse()

	token := os.Getenv("BOT_TOKEN")
	if token == "" {
		log.Fatal("BOT_TOKEN is empty: export the token you got from @BotFather")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := OpenStore(*configPath)
	if err != nil {
		log.Fatalf("open config %s: %v", *configPath, err)
	}

	// Optional gist mirror, for hosts whose disk is wiped on deploy.
	gist := newGistSyncFromEnv()
	if gist != nil {
		loadGistInto(ctx, store, gist)
	}

	app := &App{store: store, pending: make(map[int64]pendingInput)}

	b, err := bot.New(token, bot.WithDefaultHandler(app.onUpdate))
	if err != nil {
		log.Fatalf("start bot: %v", err)
	}

	if gist != nil {
		store.SetNotifier(gist.enqueue)
		go gist.run(ctx)
		log.Printf("gist sync on: %s", gist.filename)
	}

	startHealthServer(ctx, store, time.Now())

	log.Printf("tgrelay up: config=%s rules=%d", *configPath, store.Count())
	b.Start(ctx)
}

// pendingInput is a text step the bot is waiting for, per chat.
type pendingInput struct {
	action string // "add", "include" or "exclude"
	index  int    // rule index, for include and exclude
}

type App struct {
	store *Store
	mu    sync.Mutex
	// pending holds the chat whose next message answers a menu question.
	pending map[int64]pendingInput
	albums  albumSet
}

func (a *App) onUpdate(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.CallbackQuery != nil {
		a.onCallback(ctx, b, update.CallbackQuery)
		return
	}

	msg := messageOf(update)
	if msg == nil {
		return
	}

	text := strings.TrimSpace(msg.Text)
	if strings.HasPrefix(text, "/") {
		a.handleCommand(ctx, b, msg, text)
		return
	}

	// A menu step consumes the next message instead of relaying it.
	if a.consumePending(ctx, b, msg, text) {
		return
	}

	a.relayMessage(ctx, b, msg)
}

func messageOf(update *models.Update) *models.Message {
	switch {
	case update.Message != nil:
		return update.Message
	case update.ChannelPost != nil:
		return update.ChannelPost
	default:
		return nil
	}
}

func (a *App) setPending(chatID int64, p pendingInput) {
	a.mu.Lock()
	a.pending[chatID] = p
	a.mu.Unlock()
}

func (a *App) takePending(chatID int64) (pendingInput, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	p, ok := a.pending[chatID]
	if ok {
		delete(a.pending, chatID)
	}
	return p, ok
}

func (a *App) consumePending(ctx context.Context, b *bot.Bot, msg *models.Message, text string) bool {
	p, ok := a.takePending(msg.Chat.ID)
	if !ok {
		return false
	}

	switch p.action {
	case "add":
		target, err := parseChatID(text)
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, err.Error())
			return true
		}
		added, err := a.store.AddRule(msg.Chat.ID, target)
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, "Không lưu được: "+err.Error())
			return true
		}
		if !added {
			a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("%d đã có trong danh sách rồi.", target))
			return true
		}
		a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("Đã thêm: chuyển tiếp chat này sang %d.", target))
		a.showMenu(ctx, b, msg.Chat.ID, 0)
	case "srcthread", "dstthread":
		thread, err := parseThread(text)
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, err.Error())
			return true
		}
		if err := a.store.UpdateRule(msg.Chat.ID, p.index, func(rule *Rule) {
			if p.action == "srcthread" {
				rule.SourceThread = thread
			} else {
				rule.TargetThread = thread
			}
		}); err != nil {
			a.reply(ctx, b, msg.Chat.ID, "Không lưu được: "+err.Error())
			return true
		}
		if thread == 0 {
			a.reply(ctx, b, msg.Chat.ID, "Đã bỏ giới hạn topic.")
		} else {
			a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("Đã đặt topic %d.", thread))
		}
		a.showRule(ctx, b, msg.Chat.ID, 0, p.index)
	case "include", "exclude":
		words := splitWords(text)
		if err := a.store.UpdateRule(msg.Chat.ID, p.index, func(rule *Rule) {
			if p.action == "include" {
				rule.Include = words
			} else {
				rule.Exclude = words
			}
		}); err != nil {
			a.reply(ctx, b, msg.Chat.ID, "Không lưu được: "+err.Error())
			return true
		}
		if len(words) == 0 {
			a.reply(ctx, b, msg.Chat.ID, "Đã xoá hết từ khoá.")
		} else {
			a.reply(ctx, b, msg.Chat.ID, "Đã đặt từ khoá: "+joinWords(words))
		}
		a.showRule(ctx, b, msg.Chat.ID, 0, p.index)
	}
	return true
}

func (a *App) relayMessage(ctx context.Context, b *bot.Bot, msg *models.Message) {
	// An album arrives as several updates that belong together.
	if msg.MediaGroupID != "" {
		a.bufferAlbum(ctx, b, msg)
		return
	}

	text := messageText(msg)
	for _, rule := range a.store.Rules(msg.Chat.ID) {
		if !ruleMatches(rule, text, msg.MessageThreadID) {
			continue
		}
		if err := a.deliver(ctx, b, msg.Chat.ID, msg.ID, rule); err != nil {
			log.Printf("relay %d -> %d: %v", msg.Chat.ID, rule.Target, err)
		}
	}
}

func (a *App) deliver(ctx context.Context, b *bot.Bot, fromChatID int64, messageID int, rule Rule) error {
	if rule.Copy {
		_, err := b.CopyMessage(ctx, &bot.CopyMessageParams{
			ChatID:          rule.Target,
			MessageThreadID: rule.TargetThread,
			FromChatID:      fromChatID,
			MessageID:       messageID,
		})
		return err
	}
	_, err := b.ForwardMessage(ctx, &bot.ForwardMessageParams{
		ChatID:          rule.Target,
		MessageThreadID: rule.TargetThread,
		FromChatID:      fromChatID,
		MessageID:       messageID,
	})
	return err
}

func (a *App) handleCommand(ctx context.Context, b *bot.Bot, msg *models.Message, text string) {
	fields := strings.Fields(text)
	// "/relay@MyBot" and "/relay" are the same command.
	command := strings.ToLower(strings.SplitN(fields[0], "@", 2)[0])
	args := fields[1:]

	switch command {
	case "/start", "/help":
		a.reply(ctx, b, msg.Chat.ID, helpText)
	case "/settings":
		a.showMenu(ctx, b, msg.Chat.ID, 0)
	case "/id":
		reply := fmt.Sprintf("chat id: %d", msg.Chat.ID)
		if msg.MessageThreadID > 0 {
			reply += fmt.Sprintf("\ntopic id: %d", msg.MessageThreadID)
		}
		a.reply(ctx, b, msg.Chat.ID, reply)
	case "/list":
		a.reply(ctx, b, msg.Chat.ID, a.store.Describe())
	case "/fwd":
		a.commandForward(ctx, b, msg, args)
	case "/relay":
		a.commandRelay(ctx, b, msg, args)
	case "/unrelay":
		a.commandUnrelay(ctx, b, msg, args)
	default:
		a.reply(ctx, b, msg.Chat.ID, "Mình không biết lệnh đó. Gõ /help.")
	}
}

func (a *App) commandForward(ctx context.Context, b *bot.Bot, msg *models.Message, args []string) {
	if msg.ReplyToMessage == nil {
		a.reply(ctx, b, msg.Chat.ID, "Reply vào tin muốn chuyển, rồi gõ /fwd [chat_id].")
		return
	}

	target := msg.Chat.ID
	if len(args) > 0 {
		id, err := parseChatID(args[0])
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, err.Error())
			return
		}
		target = id
	}

	if err := a.deliver(ctx, b, msg.Chat.ID, msg.ReplyToMessage.ID, Rule{Target: target}); err != nil {
		a.reply(ctx, b, msg.Chat.ID, "Không chuyển được: "+err.Error())
		return
	}
	a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("Đã chuyển sang %d.", target))
}

func (a *App) commandRelay(ctx context.Context, b *bot.Bot, msg *models.Message, args []string) {
	switch len(args) {
	case 1:
		target, err := parseChatID(args[0])
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, err.Error())
			return
		}
		added, err := a.store.AddRule(msg.Chat.ID, target)
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, "Không lưu được: "+err.Error())
			return
		}
		if !added {
			a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("%d đã có trong danh sách rồi.", target))
			return
		}
		a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("Đã thêm: chuyển tiếp chat này sang %d. /unrelay để dừng.", target))
	case 2:
		source, err := parseChatID(args[0])
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, err.Error())
			return
		}
		target, err := parseChatID(args[1])
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, err.Error())
			return
		}
		added, err := a.store.AddRule(source, target)
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, "Không lưu được: "+err.Error())
			return
		}
		if !added {
			a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("%d đã chuyển sang %d rồi.", source, target))
			return
		}
		a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("Đã thêm: %d -> %d.", source, target))
	default:
		a.reply(ctx, b, msg.Chat.ID, "Dùng: /relay <target> hoặc /relay <source> <target>.")
	}
}

func (a *App) commandUnrelay(ctx context.Context, b *bot.Bot, msg *models.Message, args []string) {
	switch len(args) {
	case 0:
		n, err := a.store.RemoveAll(msg.Chat.ID)
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, "Không lưu được: "+err.Error())
			return
		}
		if n == 0 {
			a.reply(ctx, b, msg.Chat.ID, "Chat này chưa chuyển tiếp đi đâu cả.")
			return
		}
		a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("Đã dừng chuyển tiếp chat này (%d đích).", n))
	case 1:
		target, err := parseChatID(args[0])
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, err.Error())
			return
		}
		removed, err := a.store.Remove(msg.Chat.ID, target)
		if err != nil {
			a.reply(ctx, b, msg.Chat.ID, "Không lưu được: "+err.Error())
			return
		}
		if !removed {
			a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("Chat này không chuyển sang %d.", target))
			return
		}
		a.reply(ctx, b, msg.Chat.ID, fmt.Sprintf("Đã ngừng chuyển sang %d.", target))
	default:
		a.reply(ctx, b, msg.Chat.ID, "Dùng: /unrelay hoặc /unrelay <target>.")
	}
}

func (a *App) reply(ctx context.Context, b *bot.Bot, chatID int64, text string) {
	if _, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID: chatID,
		Text:   text,
	}); err != nil {
		log.Printf("reply to %d: %v", chatID, err)
	}
}

// parseThread reads a forum topic id. "-" or "0" clears the limit.
func parseThread(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "-" || raw == "0" {
		return 0, nil
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id < 0 {
		return 0, fmt.Errorf("%q không phải topic id: gõ /id trong topic để lấy số, hoặc gửi 0 để bỏ giới hạn", raw)
	}
	return id, nil
}

// parseChatID accepts a numeric chat id, which is what /id prints.
func parseChatID(raw string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q không phải chat id: gõ /id trong chat đó để lấy số", raw)
	}
	return id, nil
}
