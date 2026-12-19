package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"atrust-manager/backend"
)

//go:embed all:frontend/dist
var assets embed.FS

const defaultControlAddr = "127.0.0.1:18931"

const appIconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 128 128">
  <defs>
    <linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#3b82f6"/>
      <stop offset="100%" stop-color="#6366f1"/>
    </linearGradient>
  </defs>
  <rect width="128" height="128" rx="28" fill="url(#g)"/>
  <text x="64" y="84" text-anchor="middle" fill="#ffffff" font-family="sans-serif" font-size="60" font-weight="700">aT</text>
</svg>`

type sseEvent struct {
	Name string `json:"name"`
	Data []any  `json:"data"`
}

type eventHub struct {
	mu      sync.Mutex
	clients map[chan []byte]struct{}
}

func newEventHub() *eventHub {
	return &eventHub{clients: make(map[chan []byte]struct{})}
}

func (h *eventHub) emit(name string, data ...any) {
	if data == nil {
		data = []any{}
	}
	payload, err := json.Marshal(sseEvent{Name: name, Data: data})
	if err != nil {
		return
	}
	h.mu.Lock()
	for ch := range h.clients {
		select {
		case ch <- payload:
		default:
		}
	}
	h.mu.Unlock()
}

func (h *eventHub) subscribe() (chan []byte, func()) {
	ch := make(chan []byte, 64)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.clients, ch)
		h.mu.Unlock()
	}
}

const bridgeJS = `(function () {
  if (window.__atrustBridgeInstalled) return;
  window.__atrustBridgeInstalled = true;

  async function rpc(method, args) {
    const resp = await fetch('/__rpc/' + encodeURIComponent(method), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(args || [])
    });
    const text = await resp.text();
    let payload = {};
    if (text) {
      try { payload = JSON.parse(text); } catch (_) { payload = { error: text }; }
    }
    if (!resp.ok || payload.error) {
      throw (payload.error || ('HTTP ' + resp.status));
    }
    return payload.result;
  }

  const methods = [
    'AddServer', 'AnswerCode', 'AnswerSMSCode', 'ClashConfig', 'Connect',
    'DeleteServer', 'Disconnect', 'DisconnectAll', 'FetchAuthInfo',
    'GetCaptchaImage', 'Info', 'ListServers', 'Logs', 'OpenResource',
    'RouteTable', 'State', 'TestNetwork', 'UpdateServer', 'Workbench',
    'ListForwards', 'AddForward', 'UpdateForward', 'DeleteForward',
    'StartForward', 'StopForward', 'StopAllForwards', 'EnsureForward',
    'ResolveServerID', 'ResolveForwardID'
  ];

  const appProxy = {};
  for (const m of methods) {
    appProxy[m] = (...args) => rpc(m, args);
  }
  window.go = window.go || {};
  window.go.backend = window.go.backend || {};
  window.go.backend.App = appProxy;

  const listeners = new Map();
  let es = null;
  function connectEvents() {
    if (es) return;
    es = new EventSource('/__events');
    es.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        const list = listeners.get(msg.name);
        if (!list || list.length === 0) return;
        const keep = [];
        for (const item of list) {
          try { item.cb(...(msg.data || [])); } catch (e) { console.error(e); }
          if (item.max < 0 || ++item.count < item.max) {
            keep.push(item);
          }
        }
        listeners.set(msg.name, keep);
      } catch (e) {
        console.error('SSE parse error:', e);
      }
    };
    es.onerror = () => {
      try { es.close(); } catch (_) {}
      es = null;
      setTimeout(connectEvents, 1500);
    };
  }
  connectEvents();

  window.runtime = {
    EventsOnMultiple(eventName, callback, maxCallbacks) {
      if (!listeners.has(eventName)) listeners.set(eventName, []);
      const entry = { cb: callback, max: typeof maxCallbacks === 'number' ? maxCallbacks : -1, count: 0 };
      listeners.get(eventName).push(entry);
      return () => {
        const arr = listeners.get(eventName) || [];
        listeners.set(eventName, arr.filter((x) => x !== entry));
      };
    },
    EventsOff(eventName, ...more) {
      for (const n of [eventName, ...more]) listeners.delete(n);
    },
    EventsOffAll() {
      listeners.clear();
    },
    EventsEmit() {},
    BrowserOpenURL(url) {
      window.open(url, '_blank', 'noopener,noreferrer');
    },
    ClipboardSetText(text) {
      return navigator.clipboard ? navigator.clipboard.writeText(text) : Promise.resolve();
    },
    ClipboardGetText() {
      return navigator.clipboard ? navigator.clipboard.readText() : Promise.resolve('');
    },
    LogPrint: (...a) => console.log(...a),
    LogTrace: (...a) => console.debug(...a),
    LogDebug: (...a) => console.debug(...a),
    LogInfo: (...a) => console.info(...a),
    LogWarning: (...a) => console.warn(...a),
    LogError: (...a) => console.error(...a),
    LogFatal: (...a) => console.error(...a),
  };
})();
`

func unmarshalArg(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func handleRPC(app *backend.App, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	method := strings.TrimPrefix(r.URL.Path, "/__rpc/")
	var args []json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
		writeJSONError(w, fmt.Sprintf("invalid json args: %v", err))
		return
	}
	arg := func(i int) json.RawMessage {
		if i < len(args) {
			return args[i]
		}
		return nil
	}

	var (
		res any
		err error
	)
	switch method {
	case "Info":
		res = app.Info()
	case "ListServers":
		res = app.ListServers()
	case "ResolveServerID":
		var ref string
		_ = unmarshalArg(arg(0), &ref)
		res, err = app.ResolveServerID(ref)
	case "AddServer":
		var cfg backend.ServerConfig
		if e := unmarshalArg(arg(0), &cfg); e != nil {
			writeJSONError(w, e.Error())
			return
		}
		res, err = app.AddServer(cfg)
	case "UpdateServer":
		var cfg backend.ServerConfig
		if e := unmarshalArg(arg(0), &cfg); e != nil {
			writeJSONError(w, e.Error())
			return
		}
		err = app.UpdateServer(cfg)
	case "DeleteServer":
		var id string
		_ = unmarshalArg(arg(0), &id)
		err = app.DeleteServer(id)
	case "Connect":
		var id string
		_ = unmarshalArg(arg(0), &id)
		err = app.Connect(id)
	case "Disconnect":
		var id string
		_ = unmarshalArg(arg(0), &id)
		app.Disconnect(id)
	case "DisconnectAll":
		app.DisconnectAll()
	case "AnswerCode":
		var id, code string
		_ = unmarshalArg(arg(0), &id)
		_ = unmarshalArg(arg(1), &code)
		err = app.AnswerCode(id, code)
	case "AnswerSMSCode":
		var id, code string
		var skip bool
		_ = unmarshalArg(arg(0), &id)
		_ = unmarshalArg(arg(1), &code)
		_ = unmarshalArg(arg(2), &skip)
		err = app.AnswerSMSCode(id, code, skip)
	case "GetCaptchaImage":
		var id string
		_ = unmarshalArg(arg(0), &id)
		res, err = app.GetCaptchaImage(id)
	case "FetchAuthInfo":
		var host string
		var port int
		_ = unmarshalArg(arg(0), &host)
		_ = unmarshalArg(arg(1), &port)
		res, err = app.FetchAuthInfo(host, port)
	case "Logs":
		var id string
		_ = unmarshalArg(arg(0), &id)
		res = app.Logs(id)
	case "State":
		var id string
		_ = unmarshalArg(arg(0), &id)
		res = app.State(id)
	case "ClashConfig":
		var withRules bool
		_ = unmarshalArg(arg(0), &withRules)
		res = app.ClashConfig(withRules)
	case "RouteTable":
		res = app.RouteTable()
	case "TestNetwork":
		var req backend.TestRequest
		if e := unmarshalArg(arg(0), &req); e != nil {
			writeJSONError(w, e.Error())
			return
		}
		res, err = app.TestNetwork(req)
	case "Workbench":
		res = app.Workbench()
	case "OpenResource":
		var rawURL, serverID string
		var useProxy bool
		_ = unmarshalArg(arg(0), &rawURL)
		_ = unmarshalArg(arg(1), &serverID)
		_ = unmarshalArg(arg(2), &useProxy)
		err = app.OpenResource(rawURL, serverID, useProxy)
	case "ListForwards":
		res = app.ListForwards()
	case "ResolveForwardID":
		var ref string
		_ = unmarshalArg(arg(0), &ref)
		res, err = app.ResolveForwardID(ref)
	case "AddForward":
		var cfg backend.ForwardConfig
		if e := unmarshalArg(arg(0), &cfg); e != nil {
			writeJSONError(w, e.Error())
			return
		}
		res, err = app.AddForward(cfg)
	case "UpdateForward":
		var cfg backend.ForwardConfig
		if e := unmarshalArg(arg(0), &cfg); e != nil {
			writeJSONError(w, e.Error())
			return
		}
		err = app.UpdateForward(cfg)
	case "DeleteForward":
		var id string
		_ = unmarshalArg(arg(0), &id)
		err = app.DeleteForward(id)
	case "StartForward":
		var id string
		_ = unmarshalArg(arg(0), &id)
		err = app.StartForward(id)
	case "StopForward":
		var id string
		_ = unmarshalArg(arg(0), &id)
		err = app.StopForward(id)
	case "StopAllForwards":
		app.StopAllForwards()
	case "EnsureForward":
		var serverID, target, name, proto string
		_ = unmarshalArg(arg(0), &serverID)
		_ = unmarshalArg(arg(1), &target)
		_ = unmarshalArg(arg(2), &name)
		_ = unmarshalArg(arg(3), &proto)
		res, err = app.EnsureForward(serverID, target, name, proto)
	default:
		http.Error(w, "unknown method: "+method, http.StatusNotFound)
		return
	}

	if err != nil {
		writeJSONError(w, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"result": res})
}

func writeJSONError(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": msg})
}

func controlAddrFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("ATRUST_ADDR")); v != "" {
		return v
	}
	return defaultControlAddr
}

func isControlRunning(addr string) bool {
	client := &http.Client{Timeout: 400 * time.Millisecond}
	resp, err := client.Get("http://" + addr + "/__health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func newControlHandler(app *backend.App, hub *eventHub) (http.Handler, error) {
	subFS, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		return nil, err
	}
	rawIndex, err := fs.ReadFile(subFS, "index.html")
	if err != nil {
		return nil, err
	}
	indexHTML := strings.Replace(
		string(rawIndex),
		"<head>",
		"<head>\n    <link rel=\"icon\" type=\"image/svg+xml\" href=\"/favicon.svg\" />\n    <script src=\"/__bridge.js\"></script>",
		1,
	)

	fileServer := http.FileServer(http.FS(subFS))
	mux := http.NewServeMux()
	mux.HandleFunc("/__health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"app":"atrust-manager","ok":true}`))
	})
	mux.HandleFunc("/__bridge.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(bridgeJS))
	})
	mux.HandleFunc("/favicon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write([]byte(appIconSVG))
	})
	mux.HandleFunc("/__events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		ch, unsub := hub.subscribe()
		defer unsub()
		_, _ = w.Write([]byte(": connected\n\n"))
		flusher.Flush()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case msg := <-ch:
				_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
				flusher.Flush()
			case <-ticker.C:
				_, _ = w.Write([]byte(": ping\n\n"))
				flusher.Flush()
			}
		}
	})
	mux.HandleFunc("/__rpc/", func(w http.ResponseWriter, r *http.Request) {
		handleRPC(app, w, r)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(indexHTML))
			return
		}
		fileServer.ServeHTTP(w, r)
	})
	return mux, nil
}

// startControlServerBackground attaches the local HTTP/RPC control API to an already-created App.
func startControlServerBackground(app *backend.App, addr string) (*http.Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	hub := newEventHub()
	app.SetEventEmitter(hub.emit)
	handler, err := newControlHandler(app, hub)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	srv := &http.Server{Handler: handler}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("control server error: %v", err)
		}
	}()
	return srv, nil
}

// runDaemon starts a standalone headless control server and blocks until SIGINT/SIGTERM.
func runDaemon(addr string, onReady func(appURL string)) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s failed: %w", addr, err)
	}
	hub := newEventHub()
	app := backend.NewApp()
	app.SetEventEmitter(hub.emit)
	app.Startup(context.Background())

	handler, err := newControlHandler(app, hub)
	if err != nil {
		_ = ln.Close()
		return err
	}
	srv := &http.Server{Handler: handler}
	appURL := "http://" + addr
	go func() {
		log.Printf("aTrust Manager listening on %s (zju-connect: %s)", appURL, app.Info().ZjuConnectPath)
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("http serve error: %v", err)
		}
	}()

	if onReady != nil {
		onReady(appURL)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	app.BeforeClose(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}
