// Command awg-panel — Go-приложение панели: config → logger (log/slog) →
// store → web/i18n → маршруты → http.Server → graceful shutdown по
// SIGTERM/SIGINT (ТЗ §3.3, §13). Статусный endpoint GET /status и логи
// завершения Этапа 1 сохранены; /status перенесён в маршрутизатор panel.
//
// Сабкоманды CLI: `awg-panel bootstrap-token` печатает одноразовый
// bootstrap-токен (CLI-канал выдачи, ТЗ §7.1), `awg-panel version` — версию
// панели; обычный foreground-запуск — без аргументов.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/config"
	"amnezia-ui/internal/panel"
	"amnezia-ui/internal/server"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/sysinfo"
	"amnezia-ui/internal/tc"
	"amnezia-ui/internal/traffic"
	"amnezia-ui/internal/web"
)

const (
	component = "panel"

	readHeaderTimeout = 5 * time.Second
	writeTimeout      = 15 * time.Second
	idleTimeout       = 60 * time.Second
	shutdownWindow    = 10 * time.Second
	// reconcileBudget — бюджет стартовой реконсиляции (awg show + чтение конфига).
	reconcileBudget = 5 * time.Second
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	// CLI-канал: только печать токена; store не открывается (нет конфликта
	// блокировки bbolt с работающим процессом).
	if len(args) == 1 && args[0] == "bootstrap-token" {
		return printBootstrapToken()
	}
	if len(args) == 1 && args[0] == "version" {
		return printVersion()
	}
	// foreground-режим — без аргументов (допускается пустой аргумент Docker CMD).
	if len(args) > 0 && !(len(args) == 1 && args[0] == "") {
		fmt.Fprintln(os.Stderr, "usage: awg-panel [bootstrap-token|version]")
		return 2
	}
	return serve()
}

func printVersion() int {
	fmt.Println(store.PanelVersion)
	return 0
}

func printBootstrapToken() int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	token, err := panel.ReadTokenFile(panel.TokenPathFor(cfg.DataDir))
	if err != nil || token == "" {
		fmt.Fprintln(os.Stderr,
			"bootstrap token file not found: панель уже настроена или файл удалён")
		return 1
	}
	fmt.Println(token)
	return 0
}

func serve() int {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	startedAt := time.Now()

	cfg, err := config.Load()
	if err != nil {
		log.Error("config load failed",
			"component", component, "operation", "config", "result", "error",
			"error", err.Error())
		return 1
	}

	st, err := store.Open(filepath.Join(cfg.DataDir, store.DBFileName))
	if err != nil {
		log.Error("store open failed",
			"component", component, "operation", "store", "result", "error",
			"error", err.Error())
		return 1
	}
	defer st.Close()

	tokenPath := panel.TokenPathFor(cfg.DataDir)
	if err := panel.EnsureBootstrapToken(st, tokenPath, log); err != nil {
		log.Error("bootstrap token ensure failed",
			"component", component, "operation", "bootstrap", "result", "error",
			"error", err.Error())
		return 1
	}
	panel.FixPermissions(panel.AwgDataRoot, cfg.DataDir, tokenPath, log)

	site, err := web.New()
	if err != nil {
		log.Error("templates parse failed",
			"component", component, "operation", "templates", "result", "error",
			"error", err.Error())
		return 1
	}

	// Домен клиентов (Этап 3): runtime awg + сервисный слой A7.
	// Общий мьютекс конфига: клиенты и настройки сервера выполняют
	// read-modify-write одного awg0.conf — без общей блокировки параллельные
	// операции потеряли бы чужие правки (ТЗ §3.4).
	awgRuntime := awg.NewRuntime(panel.AwgDataRoot)
	confLock := &sync.Mutex{}
	clientSvc, err := clients.New(clients.Options{
		Store:    st,
		Runtime:  awgRuntime,
		Endpoint: cfg.ServerEndpoint,
		Logger:   log,
		ConfLock: confLock,
	})
	if err != nil {
		log.Error("clients service init failed",
			"component", component, "operation", "clients", "result", "error",
			"error", err.Error())
		return 1
	}

	// Домен настроек сервера (Этап 4): валидация до применения, syncconf или
	// контролируемый перезапуск, HPK. AfterRestart (hook tc-правил, §16.7)
	// восстанавливает цепочку ограничений после пересоздания интерфейса.
	tcManager := tc.New(tc.Options{
		Runner: awgRuntime.Runner,
		Iface:  awgRuntime.Iface,
	})
	trafficSvc, err := traffic.New(traffic.Options{
		Store:   st,
		Runtime: awgRuntime,
		TC:      tcManager,
		Clients: clientSvc,
		Logger:  log,
	})
	if err != nil {
		log.Error("traffic service init failed",
			"component", component, "operation", "traffic", "result", "error",
			"error", err.Error())
		return 1
	}

	serverSvc, err := server.New(server.Options{
		Store:           st,
		Runtime:         awgRuntime,
		Logger:          log,
		EndpointDefault: cfg.ServerEndpoint,
		ConfLock:        confLock,
		AfterRestart:    trafficSvc.RestoreAfterRestart,
		// Baked-дефолты первичной инициализации из образа; стартового
		// авто-вызова Initialize нет — инициализация только кнопкой в UI.
		DefaultsPath: server.DefaultDefaultsPath,
	})
	if err != nil {
		log.Error("server service init failed",
			"component", component, "operation", "server", "result", "error",
			"error", err.Error())
		return 1
	}

	// Системные метрики Dashboard: CPU/RAM/диск. Диск считается по файловой
	// системе каталога состояния AWG (host volume), а не по overlay контейнера.
	// Сэмплер запускается ниже вместе с фоновым тиком и живёт до отмены runCtx.
	sysSampler, err := sysinfo.New(sysinfo.Options{
		DiskPath: awgRuntime.DataRoot,
		Interval: sysinfo.DefaultInterval,
	})
	if err != nil {
		log.Error("system stats init failed",
			"component", component, "operation", "sysinfo", "result", "error",
			"error", err.Error())
		return 1
	}

	app, err := panel.New(panel.Options{
		Store:     st,
		Site:      site,
		Cfg:       cfg,
		Logger:    log,
		TokenPath: tokenPath,
		StartedAt: startedAt,
		Clients:   clientSvc,
		Server:    serverSvc,
		Traffic:   trafficSvc,
		System:    sysSampler,
		// Backup/restore (ТЗ §11, пакет 6.1c): каталог состояния awg и
		// применение восстановленного конфига штатным restart-протоколом.
		AwgDir:  awgRuntime.DataRoot,
		Runtime: awgRuntime,
		// Общий мьютекс конфига — тот же, что у clients/server (ТЗ §3.4):
		// файловая фаза restore сериализуется с read-modify-write awg0.conf.
		ConfLock: confLock,
	})
	if err != nil {
		log.Error("panel init failed",
			"component", component, "operation", "init", "result", "error",
			"error", err.Error())
		return 1
	}

	// Реконсиляция при старте (ТЗ §3.4): store ↔ [Peer] awg0.conf ↔ awg show;
	// дрейф → события журнала. Не блокирует старт:AWG может быть ещё не поднят.
	{
		ctx, cancel := context.WithTimeout(context.Background(), reconcileBudget)
		if _, err := clientSvc.Reconcile(ctx); err != nil {
			log.Error("startup reconciliation failed",
				"component", component, "operation", "reconcile", "result", "error",
				"error", err.Error())
		}
		cancel()
	}

	// Стартовый тик учёта (Этап 5): счётчики/дельты, восстановление tc-цепочки
	// после перезапуска контейнера (§6.4/§15.11) и первый снимок скоростей —
	// до открытия HTTP, чтобы Monitoring/Dashboard не стартовали с нулей.
	{
		ctx, cancel := context.WithTimeout(context.Background(), reconcileBudget)
		if err := trafficSvc.Tick(ctx); err != nil {
			log.Error("startup traffic tick failed",
				"component", component, "operation", "tick", "result", "error",
				"error", err.Error())
		}
		cancel()
	}

	// Фоновый тик учёта (5 с): квота/метрики/сверка tc (§6.2/§10/§6.4).
	runCtx, stopTraffic := context.WithCancel(context.Background())
	// Отмена на всех путях выхода (в т.ч. аварийных) — на гладком пути ниже
	// выполняется дополнительно, вместе с ожиданием завершения фоновых циклов.
	defer stopTraffic()
	trafficDone := make(chan struct{})
	go func() {
		defer close(trafficDone)
		trafficSvc.Run(runCtx)
	}()

	// Сэмплер системных метрик (2 с) — тот же runCtx: CPU/RAM/диск обновляются
	// фоном, dashboardData читает только готовый снимок.
	sysDone := make(chan struct{})
	go func() {
		defer close(sysDone)
		sysSampler.Run(runCtx)
	}()

	// stopBackground останавливает фоновые циклы и дожидается их выхода на
	// всех путях завершения процесса.
	stopBackground := func() {
		stopTraffic()
		<-trafficDone
		<-sysDone
	}
	defer stopBackground()

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Info("http server started",
			"component", component, "operation", "listen", "result", "ok",
			"addr", cfg.Addr)
		serveErr <- srv.ListenAndServe()
	}()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)

	select {
	case err := <-serveErr:
		stopBackground()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http server failed",
				"component", component, "operation", "listen", "result", "error",
				"error", err.Error())
			return 1
		}
		log.Info("http server stopped",
			"component", component, "operation", "listen", "result", "ok")
		return 0
	case sig := <-sigCh:
		log.Info("termination signal received",
			"component", component, "operation", "shutdown", "result", "start",
			"signal", sig.String())

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownWindow)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Error("graceful shutdown failed",
				"component", component, "operation", "shutdown", "result", "error",
				"error", err.Error())
			return 1
		}

		// ListenAndServe вернулся с http.ErrServerClosed; дожидаемся его,
		// чтобы исключить goroutine-утечку перед выходом.
		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http server shutdown returned unexpected error",
				"component", component, "operation", "shutdown", "result", "error",
				"error", err.Error())
			return 1
		}

		// Останавливаем фоновые циклы: cancel возвращает Run сразу, а
		// удержанный ctx тика обрывает внешние команды (tc/awg) немедленно.
		stopBackground()

		log.Info("graceful shutdown complete",
			"component", component, "operation", "shutdown", "result", "ok")
		return 0
	}
}
