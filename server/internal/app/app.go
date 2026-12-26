// Package app holds the HTTP API, realtime hub and business rules.
package app

import (
	"context"
	"database/sql"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/neighbor-app/server/internal/config"
)

type App struct {
	db      *sql.DB
	cfg     config.Config
	rl      *limiter
	sms     SMSSender
	mail    Mailer // nil when no email provider is set up
	hub     *Hub
	push    *pushState
	updates      *appUpdateState
	riderUpdates *appUpdateState
	stmts   sync.Map // prepared statements for hot queries, keyed by SQL text
	// section on/off switches, cached briefly (services.go)
	services serviceCache
	cache    struct {
		sync.Mutex
		at     time.Time
		cfg    appConfig
		admins []string
	}
	// per-IP login budgets (burst, per minute); tests raise them because every client shares 127.0.0.1
	otpIPBurst, verifyIPBurst float64
	// new food orders one customer may start (burst); tests raise it
	foodOrderBurst float64
	// reels: the private video bucket (off when not configured) and how many one person may start (burst)
	reels     *objectStore
	reelBurst float64
	refundWG  sync.WaitGroup // lets tests wait for kicked background refunds before changing cfg
	// billable Google Maps calls today: lookups (place details + addresses) and suggestions
	geoGoogle, geoGoogleSuggest googleBudget
	geoOla, geoOlaSuggest       googleBudget
}

func New(db *sql.DB, cfg config.Config) *App {
	a := &App{db: db, cfg: cfg, rl: newLimiter(), sms: newSMS(cfg.SMSProvider, cfg.MSG91AuthKey, cfg.MSG91Template), otpIPBurst: 10, verifyIPBurst: 20, foodOrderBurst: 10,
		mail: newMailer(cfg.EmailProvider, cfg.EmailAPIKey, cfg.EmailFrom)}
	if a.cfg.UploadStore == "" {
		a.cfg.UploadStore = "db"
	}
	a.reels, a.reelBurst = newObjectStore(cfg.ReelsS3Endpoint, cfg.ReelsS3Bucket, cfg.ReelsS3Region, cfg.ReelsS3KeyID, cfg.ReelsS3KeySecret), 6
	a.hub = newHub(a)
	a.push = newPushState()
	a.updates = newAppUpdateState(cfg)
	a.riderUpdates = newRiderAppUpdateState(cfg)
	_ = os.MkdirAll(cfg.UploadDir, 0o750)
	return a
}

// stmt returns a prepared statement for a hot query. Postgres then reuses the query plan,
// which matters for PostGIS queries whose planning is costly.
func (a *App) stmt(ctx context.Context, q string) (*sql.Stmt, error) {
	if v, ok := a.stmts.Load(q); ok {
		return v.(*sql.Stmt), nil
	}
	st, err := a.db.PrepareContext(ctx, q)
	if err != nil {
		return nil, err
	}
	if v, loaded := a.stmts.LoadOrStore(q, st); loaded {
		st.Close()
		return v.(*sql.Stmt), nil
	}
	return st, nil
}

func (a *App) query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	st, err := a.stmt(ctx, q)
	if err != nil {
		return nil, err
	}
	return st.QueryContext(ctx, args...)
}

func (a *App) queryRow(ctx context.Context, q string, args ...any) *sql.Row {
	st, err := a.stmt(ctx, q)
	if err != nil {
		return a.db.QueryRowContext(ctx, q, args...) // surfaces the same error through Scan
	}
	return st.QueryRowContext(ctx, args...)
}

// Start runs background work (cross-instance realtime events).
func (a *App) Start(ctx context.Context) {
	go a.hub.listen(ctx)
	go a.janitor(ctx)
	go a.sweeper(ctx)
	go a.dispatcher(ctx)
	go a.pusher(ctx)
}

func (a *App) Routes() http.Handler {
	r := chi.NewRouter()
	r.Use(a.requestID, a.recoverer, a.logRequests, securityHeaders, a.gzipResponses)

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := a.db.PingContext(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db_down"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Route("/v1", func(r chi.Router) {
		r.Use(a.cors, a.csrf, a.ipLimit, a.deadline)

		// Public downloads never need a login or a database lookup. The GitHub token remains
		// inside the server; clients only see a vetted, same-origin download path.
		r.Get("/app-update", h(a.getAppUpdate))
		r.Get("/app-update/apk/{releaseID}/{assetID}", h(a.downloadAppUpdate))
		r.Get("/app-update/rider", h(a.getRiderAppUpdate))
		r.Get("/app-update/rider/apk/{releaseID}/{assetID}", h(a.downloadRiderAppUpdate))
		r.Group(func(r chi.Router) {
			r.Use(a.loadSession)

			r.Post("/auth/otp", h(a.sendOTP))
			r.Post("/auth/verify", h(a.verifyOTP))
			r.Post("/auth/logout", h(a.logout))
			r.Get("/auth/config", h(a.authConfig))
			r.Post("/auth/google", h(a.googleLogin))
			r.Post("/auth/pin", h(a.loginPin))
			r.Post("/rzp/verify", h(a.verifyOnline))
			r.Post("/food/pay/verify", h(a.foodPayVerify))             // the food payment page; the link's key says whose order it is
			r.Post("/food/pay/test-complete", h(a.foodPayTestComplete)) // allowlisted FOOD_TEST_PAY simulator only
			r.Post("/auth/pin/forgot", h(a.forgotPin))
			r.Post("/auth/pin/forgot/verify", h(a.forgotPinVerify))
			r.Get("/uploads/{id}", h(a.getUpload))

			r.Group(func(r chi.Router) {
				r.Use(a.requireUser)
				r.Get("/me", h(a.getMe))
				r.Patch("/me", h(a.updateMe))
				r.Put("/me/nearby", h(a.updateNearby))
				r.Put("/me/pin", h(a.changePin))
				r.Get("/me/payout", h(a.getPayout))
				r.Put("/me/payout", h(a.setPayout))
				r.Post("/me/dues", h(a.claimDues))
				r.Get("/me/history", h(a.history))
				r.Get("/me/careers", h(a.careers))
				r.Put("/me/careers", h(a.careers))
				r.Get("/geo/reverse", h(a.geoReverse))
				r.Get("/geo/search", h(a.geoSearch))
				r.Get("/geo/place", h(a.geoPlaceLookup))
				r.Get("/people/{id}", h(a.person))
				r.Get("/feed", h(a.feed))
				r.Get("/ws", a.serveWS)

				// the customer side of the app only (see modes.go)
				r.Group(func(r chi.Router) {
					r.Use(a.customerSide)
					r.Post("/posts", h(a.createPost))
					r.Post("/posts/{id}/pay/online", h(a.payOnline))
					r.Post("/posts/{id}/actions", h(a.postAction))
					r.Put("/posts/{id}/offer", h(a.putOffer))
					r.Delete("/posts/{id}/offer", h(a.deleteOffer))
					r.Post("/posts/{id}/track", h(a.addTrack))
					r.Post("/posts/{id}/pay", h(a.pay))
					r.Post("/posts/{id}/fee", h(a.payFee))
					r.Post("/posts/{id}/order", h(a.placeOrder))
					r.Post("/posts/{id}/cancel-order", h(a.cancelOrder))
					r.Post("/posts/{id}/repost", h(a.repost))
					r.Post("/posts/{id}/respond", h(a.respondLeg))
					r.Post("/posts/{id}/cancel-ride", h(a.cancelRide))
					r.Get("/rides", h(a.myRides))
					r.Post("/rides/plan", h(a.planRide))
					r.Post("/rides/book", h(a.bookRide))
					r.Delete("/rides/want", h(a.deleteWant))
					r.Post("/trips", h(a.createTrip))
					r.Delete("/trips/{id}", h(a.deleteTrip))
					r.Post("/trips/{id}/offer", h(a.offerTrip))
					r.Get("/bazaar", h(a.bazaarHome))
					r.Get("/bazaar/search", h(a.bazaarSearch))
					r.Get("/shops/{id}", h(a.shopPage))
					r.Get("/products/{id}", h(a.productPage))
					r.Post("/share", h(a.share))
					// buying from the bazaar
					r.Get("/search", h(a.search))
					r.Get("/search/suggest", h(a.suggest))
					r.Post("/orders/quote", h(a.quoteOrder))
					r.Post("/orders", h(a.placeBazaarOrder))
					r.Get("/orders", h(a.myOrders))
					r.Get("/orders/{id}", h(a.myOrder))
					r.Post("/orders/{id}/cancel", h(a.cancelBazaarOrder))
					// the NeighborDoor store near the customer (store orders, store.go)
					r.Get("/store", h(a.storeHome))
					r.Post("/store/quote", h(a.storeQuoteHandler))
					r.Post("/store/orders", h(a.placeStoreOrder))
					r.Get("/store/orders", h(a.myStoreOrders))
					r.Get("/store/orders/{ref}", h(a.myStoreOrder))
					r.Post("/store/orders/{ref}/cancel", h(a.cancelStoreOrder))
					r.Post("/me/captain/apply", h(a.applyCaptain)) // becoming a delivery partner starts from the customer side
				})
				r.Get("/posts/{id}/messages", h(a.listMessages))
				r.Post("/posts/{id}/messages", h(a.sendMessage))
				r.Get("/support", h(a.getSupport))
				r.Post("/support/messages", h(a.supportMessage))
				r.Post("/support/call", h(a.supportCall))
				// the neighbourhood bazaar: sellers manage their shop; customers browse and search nearby
				r.Get("/me/shop", h(a.getMyShop))
				r.Put("/me/shop", h(a.putMyShop))
				r.Get("/me/accounts", h(a.myAccounts))
				r.Put("/me/mode", h(a.switchMode))
				// the shop side: only while switched to the shop account
				r.Group(func(r chi.Router) {
					r.Use(a.businessSide("shop"))
					r.Get("/me/shop/products", h(a.myProducts))
					r.Post("/me/shop/products", h(a.addProduct))
					r.Put("/me/shop/products/{id}", h(a.editProduct))
					r.Post("/me/shop/products/{id}/stock", h(a.setProductStock))
					r.Delete("/me/shop/products/{id}", h(a.removeProduct))
					r.Get("/me/shop/orders", h(a.shopOrders))
					r.Get("/me/shop/orders/{id}", h(a.shopOrder))
					r.Post("/me/shop/orders/{id}", h(a.shopOrderAction))
					r.Get("/me/shop/bags", h(a.shopBags))
					r.Post("/me/shop/bags/{ref}", h(a.shopBagAction))
					r.Get("/me/shop/ledger", h(a.shopLedger))
				})
				// the captain (delivery partner) side: only while switched to the captain account
				r.Group(func(r chi.Router) {
					r.Use(a.businessSide("captain"))
					r.Get("/me/captain", h(a.getMyCaptain))
					r.Put("/me/captain/online", h(a.setCaptainOnline))
					r.Put("/me/captain/loc", h(a.setCaptainOnline))
					r.Get("/me/captain/jobs", h(a.captainJobs))
					r.Post("/me/captain/jobs/{id}", h(a.captainJobAction))
					r.Get("/me/captain/ledger", h(a.captainLedger))
				})
				// Food (food_*.go). A restaurant's team sets up its menu before launch, so the partner side is not
				// behind the `food` switch; everything a customer can reach is.
				r.Route("/food", func(r chi.Router) {
					r.Get("/partner/restaurants", h(a.partnerRestaurants))
					r.Route("/partner/restaurants/{id}", func(r chi.Router) {
						r.Get("/", h(a.partnerRestaurantDetail))
						r.Put("/logo", h(a.partnerSetLogo))
						r.Get("/earnings", h(a.partnerEarnings))
						r.Get("/history", h(a.partnerHistory))
						r.Get("/reels", h(a.partnerReels))
						r.Post("/reels", h(a.partnerCreateReel))
						r.Post("/reels/{reelId}/uploaded", h(a.partnerReelUploaded))
						r.Delete("/reels/{reelId}", h(a.partnerDeleteReel))
						r.Get("/menu", h(a.partnerMenu))
						r.Post("/categories", h(a.partnerCreateCategory))
						r.Post("/items", h(a.partnerCreateItem))
						r.Patch("/items/{itemId}", h(a.partnerUpdateItem))
						r.Put("/items/{itemId}/available", h(a.partnerItemAvailable))
						r.Delete("/items/{itemId}", h(a.partnerArchiveItem))
						r.Put("/open", h(a.partnerSetOpen))
						r.Put("/busy", h(a.partnerSetBusy))
						r.Get("/orders", h(a.partnerOrders))
						r.Post("/orders/{orderId}", h(a.partnerOrderAction))
					})
					// The rider app. Not behind the `food` switch: a delivery in hand must be finishable.
					r.Route("/rider", func(r chi.Router) {
						r.Get("/", h(a.riderHome))
						r.Get("/earnings", h(a.riderEarnings))
						r.Put("/online", h(a.riderSetOnline))
						r.Put("/loc", h(a.riderSetLoc))
						r.Put("/break", h(a.riderBreak))
						r.Post("/offers/{id}", h(a.riderOfferAction))
						r.Post("/tasks/{id}", h(a.riderTaskAction))
					})
					// An order that exists stays reachable while the switch is off: its owner can still see it,
					// finish paying (and be refunded) or cancel it. Only starting something new is behind the switch.
					r.Get("/orders/{id}", h(a.foodMyOrder))
					r.Post("/orders/{id}/pay", h(a.foodVerifyPayment))
					r.Post("/orders/{id}/cancel", h(a.foodCancelOrder))
					r.Post("/orders/{id}/choice", h(a.foodOrderChoice))
					r.Delete("/reels/{id}", h(a.foodDeleteReel)) // a person can always take their own video down
					r.Group(func(r chi.Router) {
						r.Use(a.requireService("food"))
						r.Get("/addresses", h(a.foodAddresses))
						r.Post("/addresses", h(a.foodAddAddress))
						r.Delete("/addresses/{id}", h(a.foodRemoveAddress))
						r.Post("/orders", h(a.foodPlaceOrder))
						r.Get("/orders", h(a.foodMyOrders))
						r.Get("/home", h(a.foodHome))
						r.Get("/gallery", h(a.foodGallery))
						r.Get("/suggest", h(a.foodSuggest))
						r.Get("/banners", h(a.foodBanners))
						r.Post("/banners/seen", h(a.foodBannerSeen))
						r.Post("/banners/{id}/click", h(a.foodBannerClick))
						r.Get("/restaurants/{id}", h(a.foodRestaurant))
						r.Get("/items/{id}", h(a.foodItem))
						r.Post("/quote", h(a.foodQuoteHandler))
						r.Get("/deals", h(a.foodDeals))
						r.Post("/deals/{id}/quote", h(a.foodDealQuote))
						r.Post("/deals/{id}/order", h(a.foodDealOrder))
						r.Get("/reels", h(a.foodReels))
						r.Get("/reels/mine", h(a.foodMyReels))
						r.Post("/reels", h(a.foodCreateReel))
						r.Post("/reels/{id}/uploaded", h(a.foodReelUploaded))
						r.Get("/me/commissions", h(a.foodMyCommissions))
					})
				})
				r.Post("/uploads", h(a.upload))
				r.Post("/uploads/{id}/link", h(a.fileLink))
				r.Get("/push/config", h(a.pushConfig))
				r.Put("/push/device", h(a.putPushDevice))
				r.Delete("/push/device", h(a.deletePushDevice))
				r.Post("/staff/invite/accept", h(a.staffInviteAccept)) // the only way to become staff

				// customer care desk (/crm page): staff with support_desk, unlocked with the admin PIN
				r.Route("/crm", func(r chi.Router) {
					r.Use(a.requireAdmin, a.requireAdminUnlocked, a.requireSupportDesk)
					r.Get("/me", h(a.crmMe))
					r.Get("/tickets", h(a.crmTickets))
					r.Get("/tickets/{id}", h(a.crmTicket))
					r.Post("/tickets/{id}", h(a.crmAction))
					r.Post("/tickets/{id}/messages", h(a.crmReply))
					r.Post("/tickets/{id}/phone", h(a.crmPhone))
				})

				r.Route("/admin", func(r chi.Router) {
					r.Use(a.requireAdmin)
					r.Get("/pin", h(a.pinStatus))
					r.Post("/pin/unlock", h(a.pinUnlock))
					r.Post("/totp/setup", h(a.totpSetup))
					r.Post("/totp/confirm", h(a.totpConfirm))
					r.Group(func(r chi.Router) {
						r.Use(a.requireAdminUnlocked)
						r.Get("/access", h(a.adminAccess))
						r.Get("/users", h(a.adminUsers))
						r.Get("/posts", h(a.adminPosts))
						r.Get("/posts/{id}", h(a.adminPostDetail))
						r.Get("/finance", h(a.adminFinance))
						r.Get("/payments", h(a.adminPayments))
						r.Get("/payment-reviews", h(a.adminPaymentReviews))
						r.Get("/audit", h(a.adminAudit))
						r.Put("/pin", h(a.pinSet))
						r.Delete("/pin", h(a.pinClear))
						r.Post("/pin/lock", h(a.pinLock))
						r.Post("/totp/reset", h(a.totpReset))
						r.Post("/fresh", h(a.adminFresh))
						r.Get("/staff/invites", h(a.adminInvites))
						r.Post("/staff/invites", h(a.adminInviteCreate))
						r.Post("/staff/invites/{id}/revoke", h(a.adminInviteRevoke))
						r.Get("/approvals", h(a.adminApprovals))
						r.Post("/approvals/{id}", h(a.adminApprovalAction))
						r.Get("/overview", h(a.adminOverview))
						r.Get("/search-report", h(a.searchReport))
						r.Get("/stores", h(a.adminStores))
						r.Post("/stores", h(a.adminCreateStore))
						r.Get("/stores/{code}", h(a.adminStore))
						r.Post("/stores/{code}", h(a.adminStoreAction))
						r.Get("/catalog", h(a.adminCatalog))
						r.Post("/catalog", h(a.adminCreateCatalog))
						r.Get("/catalog/{id}", h(a.adminCatalogItem))
						r.Post("/catalog/{id}", h(a.adminCatalogAction))
						r.Get("/shops/{code}/catalog", h(a.adminShopCatalog))
						r.Post("/shops/{code}/catalog", h(a.adminShopCatalogAction))
						r.Get("/users/{id}", h(a.adminUser))
						r.Post("/posts/{id}", h(a.adminPostAction))
						r.Post("/users/{id}", h(a.adminUserAction))
						r.Get("/captains", h(a.adminCaptains))
						r.Post("/captains/{id}", h(a.adminCaptainAction))
						r.Get("/store-orders", h(a.adminStoreOrders))
						r.Post("/store-orders/{ref}", h(a.adminStoreOrderAction))
						r.Get("/ledger", h(a.adminLedger))
						r.Get("/ledger/{code}", h(a.adminLedgerParty))
						r.Post("/ledger/{code}", h(a.adminLedgerSettle))
						r.Put("/config", h(a.adminConfig))
						r.Post("/push", h(a.adminPush))
						r.Get("/services", h(a.adminServices))
						r.Put("/services/{key}", h(a.adminSetService))
						r.Get("/food/settings", h(a.adminFoodSettings))
						r.Put("/food/settings", h(a.adminSetFoodSettings))
						r.Get("/food/restaurants", h(a.adminRestaurants))
						r.Post("/food/restaurants", h(a.adminCreateRestaurant))
						r.Patch("/food/restaurants/{id}", h(a.adminUpdateRestaurant))
						r.Post("/food/restaurants/{id}/inspection", h(a.adminInspectRestaurant))
						r.Post("/food/restaurants/{id}/status", h(a.adminRestaurantStatus))
						r.Get("/food/restaurants/{id}/team", h(a.adminRestaurantTeam))
						r.Post("/food/restaurants/{id}/team", h(a.adminRestaurantTeamChange))
						r.Patch("/food/restaurants/{id}/items/{itemId}/commission", h(a.adminItemCommission))
						r.Post("/food/areas", h(a.adminCreateArea))
						r.Get("/food/overview", h(a.adminFoodOverview))
						r.Get("/food/orders", h(a.adminFoodOrders))
						r.Get("/food/orders/{id}", h(a.adminFoodOrder))
						r.Post("/food/orders/{id}", h(a.adminFoodOrderAction))
						r.Post("/food/orders/{id}/reveal", h(a.adminFoodReveal))
						r.Get("/food/refunds", h(a.adminFoodRefunds))
						r.Post("/food/refunds/{id}/retry", h(a.adminFoodRefundRetry))
						r.Get("/food/riders", h(a.adminFoodRiders))
						r.Get("/food/kitchens/health", h(a.adminFoodKitchenHealth))
						r.Get("/food/reels", h(a.adminReels))
						r.Post("/food/reels/{id}", h(a.adminReelAction))
						r.Post("/food/restaurants/{id}/payout", h(a.adminRestaurantPayout))
						r.Post("/food/commissions/{id}/paid", h(a.adminMarkCommissionPaid))
						r.Get("/food/banners", h(a.adminFoodBanners))
						r.Post("/food/banners", h(a.adminCreateFoodBanner))
						r.Patch("/food/banners/{id}", h(a.adminUpdateFoodBanner))
						r.Delete("/food/banners/{id}", h(a.adminArchiveFoodBanner))
					})
				})
			})
		})
	})

	// online payments: Razorpay checkout page and Razorpay's webhook (outside /v1: no app headers)
	r.Get("/pay/{order}", a.payPage)
	r.Get("/pay/food/{id}", a.foodPayPage)
	r.Post("/hooks/razorpay", h(a.rzpWebhook))

	// shared cards: public preview pages, Android App Links verification and the app download (outside /v1)
	r.Get("/.well-known/assetlinks.json", a.androidAssetLinks)
	r.Get("/s/{id}", a.sharePage)
	r.Get("/s/{id}/image", a.shareImage)
	r.Get("/f/d/{id}", a.foodShareDishPage)
	r.Get("/f/r/{id}", a.foodShareRestaurantPage)
	r.Get("/download", a.downloadApp)

	// the website
	r.Handle("/*", a.static())
	return r
}

// ---------- middleware ----------

// requestTimeout bounds every API request. database/sql cancels the running query when the request's context
// ends, so a stuck query or a slow outside service gives its pooled connection back instead of holding it.
const requestTimeout = 25 * time.Second

// deadline puts requestTimeout on API requests. The realtime socket and file transfers are long-lived by
// nature and keep the plain request context.
func (a *App) deadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/v1/ws" || strings.HasPrefix(p, "/v1/uploads") || strings.HasPrefix(p, "/v1/app-update/apk/") || strings.HasPrefix(p, "/v1/app-update/rider/apk/") {
			next.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type ctxKey int

const (
	keyRID ctxKey = iota
	keyUser
	keySession
	keyRevoked
)

func requestID(r *http.Request) string { s, _ := r.Context().Value(keyRID).(string); return s }

// begin starts a transaction tagged with the signed-in user and a source ("" for the user themselves,
// "admin", "razorpay", "sweep"), which the deal_events and payment_ledger triggers record.
func (a *App) begin(ctx context.Context, source string) (*sql.Tx, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	actor := ""
	if u, _ := ctx.Value(keyUser).(*user); u != nil {
		actor = strconv.FormatInt(u.ID, 10)
	}
	if actor == "" && source == "" {
		return tx, nil
	}
	if _, err := tx.ExecContext(ctx, `SELECT set_config('neighbor.actor', $1, true), set_config('neighbor.source', $2, true)`, actor, source); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func (a *App) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := randToken(8)
		w.Header().Set("X-Request-Id", rid)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), keyRID, rid)))
	})
}

func (a *App) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				slog.Error("panic", "err", v, "path", r.URL.Path, "rid", requestID(r))
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": map[string]string{"code": "internal", "message": "Something went wrong on our side."}})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(c int) { s.status = c; s.ResponseWriter.WriteHeader(c) }

// Hijack keeps WebSocket upgrades working through the logging wrapper.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (a *App) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			slog.Info("req", "m", r.Method, "p", r.URL.Path, "s", sw.status, "ms", time.Since(start).Milliseconds(), "rid", requestID(r))
		}
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Permissions-Policy", "geolocation=(self), camera=(self), microphone=(self)")
		hd.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' https://cdnjs.cloudflare.com https://accounts.google.com/gsi/client; "+
			"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com https://cdnjs.cloudflare.com https://accounts.google.com/gsi/style; font-src https://fonts.gstatic.com; "+
			"img-src 'self' data: blob: https://tile.openstreetmap.org https://*.tile.openstreetmap.org https://*.googleusercontent.com; "+
			"frame-src https://accounts.google.com/gsi/; "+
			"media-src 'self' blob:; connect-src 'self' https://accounts.google.com/gsi/; worker-src 'self'; manifest-src 'self'; "+
			"frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

func (a *App) originAllowed(r *http.Request, origin string) bool {
	if origin == "" {
		return true
	}
	if strings.EqualFold(strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://"), r.Host) {
		return true
	}
	for _, o := range a.cfg.AllowedOrigins {
		if strings.EqualFold(o, origin) {
			return true
		}
	}
	return false
}

func (a *App) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && a.originAllowed(r, origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Requested-With")
				w.Header().Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// csrf: every state-changing request must come from an allowed origin and carry X-Requested-With,
// which a plain cross-site form cannot set. The session cookie is also SameSite=Lax.
func (a *App) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !a.originAllowed(r, r.Header.Get("Origin")) || r.Header.Get("X-Requested-With") != "neighbor" {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": map[string]string{"code": "csrf", "message": "Request blocked."}})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP is the caller's address for rate limits and audit rows. Behind a proxy (TRUST_PROXY=true) it is
// read from X-Forwarded-For, where every proxy appends the address it saw but nobody removes what the caller
// sent: on Render a request arrives as "<anything the caller wrote>, <real client>, <Cloudflare edge>".
// So the client is the rightmost hop that isn't one of our proxies; never the leftmost, which is forgeable.
func (a *App) clientIP(r *http.Request) string {
	remote, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		remote = r.RemoteAddr
	}
	if a.cfg.TrustProxy {
		if ip := forwardedClient(r.Header.Values("X-Forwarded-For")); ip != "" {
			return ip
		}
	}
	return remote
}

// forwardedClient walks X-Forwarded-For from the right, skipping our proxies (private networks and
// Cloudflare). It returns "" when a hop our proxies wrote can't be read, so the caller falls back to the socket.
func forwardedClient(headers []string) string {
	var hops []string
	for _, h := range headers {
		for _, p := range strings.Split(h, ",") {
			if p = strings.TrimSpace(p); p != "" {
				hops = append(hops, p)
			}
		}
	}
	leftmost := ""
	for i := len(hops) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(hops[i])
		if err != nil {
			return ""
		}
		ip = ip.Unmap()
		if !trustedProxy(ip) {
			return ip.String()
		}
		leftmost = ip.String()
	}
	return leftmost // every hop is internal (a load test, or a call from inside the network)
}

// cloudflareNets are Cloudflare's published edge ranges (https://www.cloudflare.com/ips/, checked 2026-11-12).
var cloudflareNets = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
		"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
		"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
		"2a06:98c0::/29", "2c0f:f248::/32",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10") // carrier-grade NAT, used inside hosting networks

func trustedProxy(ip netip.Addr) bool {
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || sharedAddressSpace.Contains(ip) {
		return true
	}
	for _, n := range cloudflareNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func (a *App) ipLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.rl.allow("ip:"+a.clientIP(r), 120, 600) {
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]string{"code": "rate_limited", "message": errRate.Message}})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- static site ----------

func (a *App) static() http.Handler {
	root, _ := filepath.Abs(a.cfg.WebDir)
	fs := http.FileServer(http.Dir(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path { // public pages with clean links (needed by Google sign-in)
		case "/crm": // the customer care desk page; all of its data needs a staff login
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFile(w, r, filepath.Join(root, "crm.html"))
			return
		case "/ops": // the food desk page for staff. It is one self-contained file, so its policy allows nothing from outside.
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Content-Security-Policy", opsPagePolicy)
			http.ServeFile(w, r, filepath.Join(root, "ops.html"))
			return
		case "/partner": // the restaurant's own page. One self-contained file; its only pictures are this server's uploads.
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Content-Security-Policy", partnerPagePolicy)
			http.ServeFile(w, r, filepath.Join(root, "partner.html"))
			return
		case "/privacy", "/terms", "/refund", "/shipping", "/contact":
			w.Header().Set("Cache-Control", "public, max-age=3600")
			http.ServeFile(w, r, filepath.Join(root, r.URL.Path[1:]+".html"))
			return
		}
		p := filepath.Join(root, filepath.Clean("/"+r.URL.Path))
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			r.URL.Path = "/" // single page app
		}
		if r.URL.Path == "/" || r.URL.Path == "/sw.js" { // always the newest page and service worker
			w.Header().Set("Cache-Control", "no-cache")
		}
		fs.ServeHTTP(w, r)
	})
}

// partnerPagePolicy is the Content-Security-Policy of /partner: like /ops, plus pictures from this server
// (dish photos, the logo), blobs while uploading photos, and direct MP4 uploads to Cloudflare R2.
const partnerPagePolicy = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self' https://*.r2.cloudflarestorage.com; " +
	"img-src 'self' blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// opsPagePolicy is the Content-Security-Policy of /ops: inline script and style of the page itself, requests to this
// server only, and same-origin banner images (plus local preview blobs while uploading). Nothing from outside.
const opsPagePolicy = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; " +
	"img-src 'self' blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
