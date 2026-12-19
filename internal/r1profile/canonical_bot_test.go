package r1profile

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
)

func TestCanonicalCustomerNotificationsUseRegisteredTelegramTransport(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := repository.New(db)
	notificationRepo := *repo
	notificationRepo.User = canonicalNotificationUsers{UserRepository: repo.User, db: db}
	ownerID := uuid.New()
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT users.id, users.verified_email, users.telegram_id, users.access_state,
		       account_entitlement_projection.expiry_at, users.onboarding_completed
		FROM users
		LEFT JOIN account_entitlement_projection ON account_entitlement_projection.user_id=users.id
		WHERE users.id=$1`)).WithArgs(ownerID).WillReturnRows(sqlmock.NewRows([]string{"id", "verified_email", "telegram_id", "access_state", "expiry_at", "onboarding_completed"}).AddRow(ownerID, nil, int64(94004), "enabled", nil, true))
	ingress := &CanonicalIngress{
		orders:           &v1candidate.OrderReads{},
		reader:           &v1candidate.RestoreSessionReader{},
		customerNotifier: notifier.NewCompositeNotifier(nil, &notificationRepo, nil),
	}

	wire := &assemblyTelegram{}
	b, err := tele.NewBot(tele.Settings{Token: "123:fixture", Offline: true, Synchronous: true, Client: &http.Client{Transport: wire}})
	require.NoError(t, err)
	b.Me = &tele.User{ID: 123, Username: "fixture_bot"}
	require.NoError(t, ingress.RegisterCanonicalBot(b))

	require.NoError(t, ingress.customerNotifier.Send(context.Background(), ownerID, "Проверка уведомления"))
	require.NoError(t, mock.ExpectationsWereMet())
	request := wire.take()
	require.Contains(t, wire.takePaths(), "/sendMessage")
	require.Contains(t, request, `"chat_id":"94004"`)
	require.Contains(t, request, "Проверка уведомления")
}

func TestCanonicalTelegramMenuUsesExistingMiniAppRoutes(t *testing.T) {
	markup := canonicalTelegramMenu("https://my.example.test/app/")
	var urls []string
	for _, row := range markup.InlineKeyboard {
		for _, button := range row {
			require.NotNil(t, button.WebApp)
			urls = append(urls, button.WebApp.URL)
		}
	}
	require.Equal(t, []string{
		"https://my.example.test/app/",
		"https://my.example.test/app/account",
		"https://my.example.test/app/billing",
		"https://my.example.test/app/setup",
		"https://my.example.test/app/support",
	}, urls)
}

func TestCanonicalBotCanStartWithoutBusinessPolicy(t *testing.T) {
	wire := &assemblyTelegram{}
	b, err := tele.NewBot(tele.Settings{Token: "123:fixture", Offline: true, Synchronous: true, Client: &http.Client{Transport: wire}})
	require.NoError(t, err)
	b.Me = &tele.User{ID: 123, Username: "fixture_bot"}
	ingress := &CanonicalIngress{reader: &v1candidate.RestoreSessionReader{}}
	require.NoError(t, ingress.RegisterCanonicalBot(b))

	for i, command := range []struct{ text, response string }{
		{text: "/orders", response: "Список заказов временно недоступен."},
		{text: "/status", response: "Статус подписки временно недоступен."},
	} {
		b.ProcessUpdate(tele.Update{ID: i + 1, Message: &tele.Message{
			ID: i + 1, Sender: &tele.User{ID: 94001}, Chat: &tele.Chat{ID: 94001, Type: tele.ChatPrivate}, Text: command.text,
		}})
		require.Contains(t, wire.take(), command.response)
	}
}

func TestCanonicalBotSQLRegisteredReadsOwnershipHoldAndSecurity(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	wire := &assemblyTelegram{}
	b, err := tele.NewBot(tele.Settings{Token: "123:fixture", Offline: true, Synchronous: true, Client: &http.Client{Transport: wire}, OnError: func(e error, _ tele.Context) { t.Errorf("local canonical bot: %v", e) }})
	require.NoError(t, err)
	b.Me = &tele.User{ID: 123, Username: "fixture_bot"}

	f.cfg.Business = businessFixturePolicy()
	f.cfg.Telegram = b
	f.cfg.Auth.Config.MiniAppURL = "https://my.example.test/app/"
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	f.startup = started
	offer := seedCanonicalMonthly(t, f, f.now)
	cookie, _ := f.mini(t, 94001)
	_, _ = f.mini(t, 94002)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=94001`).Scan(&owner))
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 4, Currency: "RUB", Revision: 1})
	w := f.request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 201, w.Code, w.Body.String())
	var order orderdto.ReadView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &order))
	command := func(sender, chat int64, kind tele.ChatType, text string) string {
		b.ProcessUpdate(tele.Update{ID: 1, Message: &tele.Message{ID: 1, Sender: &tele.User{ID: sender}, Chat: &tele.Chat{ID: chat, Type: kind}, Text: text}})
		return wire.take()
	}
	require.Empty(t, command(94001, -1, tele.ChatGroup, "/orders"))
	listed := command(94001, 94001, tele.ChatPrivate, "/orders")
	require.Contains(t, listed, order.ID)
	require.Contains(t, listed, "249,00")
	require.Contains(t, listed, "Расчёт")
	require.NotContains(t, listed, order.Purchased.SnapshotHash)
	require.Contains(t, command(94001, 94001, tele.ChatPrivate, "/orders "+order.ID), order.ID)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.ProcessUpdate(tele.Update{ID: 1, Message: &tele.Message{ID: 1, Sender: &tele.User{ID: 94001}, Chat: &tele.Chat{ID: 94001, Type: tele.ChatPrivate}, Text: "/orders"}})
		}()
	}
	wg.Wait()
	require.Equal(t, 8, strings.Count(wire.take(), order.ID), "bounded concurrent commands must all complete")

	require.NotContains(t, command(94002, 94002, tele.ChatPrivate, "/orders "+order.ID), order.ID)
	require.Contains(t, command(94002, 94002, tele.ChatPrivate, "/orders"), "Заказов пока нет")
	require.Contains(t, command(94001, 94001, tele.ChatPrivate, "/status"), "не подтверждён")
	menu := command(94001, 94001, tele.ChatPrivate, "/start")
	appURLs := func(raw string) []string {
		var sent struct {
			ReplyMarkup string `json:"reply_markup"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &sent))
		var markup struct {
			InlineKeyboard [][]struct {
				WebApp *struct {
					URL string `json:"url"`
				} `json:"web_app"`
			} `json:"inline_keyboard"`
		}
		require.NoError(t, json.Unmarshal([]byte(sent.ReplyMarkup), &markup))
		var urls []string
		for _, row := range markup.InlineKeyboard {
			for _, button := range row {
				if button.WebApp != nil {
					urls = append(urls, button.WebApp.URL)
				}
			}
		}
		return urls
	}
	require.Contains(t, appURLs(menu), "https://my.example.test/app/")
	require.Contains(t, appURLs(menu), "https://my.example.test/app/account")
	require.Contains(t, appURLs(menu), "https://my.example.test/app/billing")
	require.Contains(t, appURLs(command(94001, 94001, tele.ChatPrivate, "/buy")), "https://my.example.test/app/billing")
	require.Contains(t, appURLs(command(94001, 94001, tele.ChatPrivate, "/support")), "https://my.example.test/app/support")
	require.Contains(t, command(94003, 94003, tele.ChatPrivate, "/orders"), "Данные недоступны")
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM users WHERE telegram_id=94003`).Scan(&count))
	require.Zero(t, count, "read commands cannot create identities")
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true`)
	require.NoError(t, err)
	held := command(94001, 94001, tele.ChatPrivate, "/orders")
	require.Contains(t, held, "восстанавливается")
	require.NotContains(t, held, order.ID)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_epoch=$1`, uuid.NewString())
	require.NoError(t, err)
	require.Contains(t, command(94001, 94001, tele.ChatPrivate, "/orders"), order.ID, "fresh commands read the current primary epoch")
	_, err = f.f.DB.Exec(`UPDATE users SET access_state='disabled',disabled_reason='fixture_owner_disable',revision=revision+1 WHERE id=$1`, owner)
	require.NoError(t, err)
	require.NotContains(t, command(94001, 94001, tele.ChatPrivate, "/orders"), order.ID)
	_, err = f.f.DB.Exec(`UPDATE users SET access_state='enabled',disabled_reason=NULL,revision=revision+1 WHERE id=$1`, owner)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO security_restrictions(operation_id,subject_kind,subject_id,revision,kind,payload_hash,restore_epoch,protection_state) SELECT $1,'user',$2,1,'ban',$3,restore_epoch,'confirmed' FROM security_recovery_state`, uuid.NewString(), owner, strings.Repeat("a", 64))
	// The fixture uses the same restrictive tombstone schema as the security journal.
	require.NoError(t, err)
	require.NotContains(t, command(94001, 94001, tele.ChatPrivate, "/orders"), order.ID)
}
