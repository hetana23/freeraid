package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"

	"github.com/openraid/openraid/internal/apps"
	"github.com/openraid/openraid/internal/config"
	"github.com/openraid/openraid/internal/inventory"
	"github.com/openraid/openraid/internal/storage"
)

// Docker apps — docs/ko/design-docker.md. Without an app manager
// (development backends) the list and start/stop use the mock inventory and
// the other endpoints answer 501.

func (s *Server) routeApps() {
	s.mux.HandleFunc("GET /api/v1/apps", s.listApps)
	s.mux.HandleFunc("POST /api/v1/apps/{name}/start", s.setApp(true))
	s.mux.HandleFunc("POST /api/v1/apps/{name}/stop", s.setApp(false))
	s.mux.HandleFunc("POST /api/v1/apps/check", s.withApps(s.checkApp))
	s.mux.HandleFunc("POST /api/v1/apps/form", s.withApps(readAppForm))
	s.mux.HandleFunc("POST /api/v1/apps", s.withApps(s.createApp))
	s.mux.HandleFunc("GET /api/v1/apps/{name}", s.withApps(s.getApp))
	s.mux.HandleFunc("PUT /api/v1/apps/{name}", s.withApps(s.updateApp))
	s.mux.HandleFunc("DELETE /api/v1/apps/{name}", s.withApps(s.deleteApp))
	s.mux.HandleFunc("GET /api/v1/apps/{name}/logs", s.withApps(s.appLogs))
	s.mux.HandleFunc("POST /api/v1/apps/check-updates", s.withApps(s.checkAppUpdates))
	s.mux.HandleFunc("POST /api/v1/apps/{name}/update", s.withApps(s.updateAppImages))
	s.mux.HandleFunc("POST /api/v1/apps/backup", s.withApps(s.backupApps))
	s.mux.HandleFunc("POST /api/v1/apps/move-appdata", s.withApps(func(w http.ResponseWriter, _ *http.Request) {
		if names, _ := s.apps.Leftover(); len(names) == 0 {
			writeError(w, http.StatusConflict, "옮길 앱 폴더가 없습니다")
			return
		}
		s.runJob(w, "app-move", func(ctx context.Context, report func(storage.Progress)) error {
			return s.apps.MoveAppData(ctx, func(line string) {
				report(storage.Progress{Indefinite: true, Message: line, LogLine: line})
			})
		})
	}))
	// Publish ports on a container other apps go through (a VPN).
	s.mux.HandleFunc("POST /api/v1/app-ports", s.withApps(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Container string   `json:"container"`
			Ports     []string `json:"ports"`
		}
		if !decode(w, r, &body) {
			return
		}
		appError(w, s.apps.OpenPorts(r.Context(), body.Container, body.Ports), http.StatusAccepted)
	}))
	s.mux.HandleFunc("GET /api/v1/apps/settings", s.withApps(func(w http.ResponseWriter, _ *http.Request) {
		st := s.apps.Settings()
		st.Leftover, st.LeftoverBytes = s.apps.Leftover() // walks the folders: only here
		writeJSON(w, http.StatusOK, st)
	}))
	s.mux.HandleFunc("PUT /api/v1/apps/settings", s.withApps(func(w http.ResponseWriter, r *http.Request) {
		body := s.apps.Settings() // what the request leaves out stays
		if !decode(w, r, &body) {
			return
		}
		appError(w, s.apps.SaveSettings(body), http.StatusNoContent)
	}))
	for path, paused := range map[string]bool{"pause": true, "resume": false} {
		s.mux.HandleFunc("POST /api/v1/apps/{name}/"+path, s.withApps(func(w http.ResponseWriter, r *http.Request) {
			appError(w, s.apps.SetPaused(r.Context(), r.PathValue("name"), paused), http.StatusAccepted)
		}))
	}
	s.mux.HandleFunc("POST /api/v1/apps/{name}/restart", s.withApps(func(w http.ResponseWriter, r *http.Request) {
		appError(w, s.apps.Restart(r.Context(), r.PathValue("name")), http.StatusAccepted)
	}))
	s.mux.HandleFunc("PUT /api/v1/apps/{name}/autostart", s.withApps(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			On bool `json:"on"`
		}
		if !decode(w, r, &body) {
			return
		}
		appError(w, s.apps.SetAutostart(r.PathValue("name"), body.On), http.StatusNoContent)
	}))
	s.mux.HandleFunc("PUT /api/v1/apps/{name}/autoupdate", s.withApps(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			On bool `json:"on"`
		}
		if !decode(w, r, &body) {
			return
		}
		appError(w, s.apps.SetAutoUpdate(r.PathValue("name"), body.On), http.StatusNoContent)
	}))
	s.mux.HandleFunc("GET /api/v1/apps/{name}/backups", s.withApps(func(w http.ResponseWriter, r *http.Request) {
		list, err := s.apps.Backups(r.PathValue("name"))
		if err != nil {
			appError(w, err, 0)
			return
		}
		writeJSON(w, http.StatusOK, list)
	}))
	s.mux.HandleFunc("POST /api/v1/apps/{name}/restore", s.withApps(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			At string `json:"at"`
		}
		if !decode(w, r, &body) {
			return
		}
		appError(w, s.apps.Restore(r.Context(), r.PathValue("name"), body.At), http.StatusAccepted)
	}))
	s.mux.HandleFunc("GET /api/v1/apps/{name}/terminal", s.withApps(s.appTerminal))
	answer := func(f func(r *http.Request) (any, error)) http.HandlerFunc {
		return s.withApps(func(w http.ResponseWriter, r *http.Request) {
			v, err := f(r)
			if err != nil {
				appError(w, err, 0)
				return
			}
			writeJSON(w, http.StatusOK, v)
		})
	}
	s.mux.HandleFunc("GET /api/v1/app-store", answer(func(r *http.Request) (any, error) { return apps.Store(r.Context()) }))
	s.mux.HandleFunc("GET /api/v1/app-store/search", answer(func(r *http.Request) (any, error) {
		return apps.Search(r.Context(), r.URL.Query().Get("q"))
	}))
	s.mux.HandleFunc("GET /api/v1/app-store/image", answer(func(r *http.Request) (any, error) {
		return s.apps.Needs(r.Context(), r.URL.Query().Get("ref"))
	}))
	s.mux.HandleFunc("GET /api/v1/system/folders", answer(func(r *http.Request) (any, error) {
		if r.URL.Query().Get("root") == "cache" { // the SSD pool (share locations)
			return apps.SubFoldersIn(config.CacheMount, r.URL.Query().Get("path"))
		}
		return apps.SubFolders(r.URL.Query().Get("path"))
	}))
	s.mux.HandleFunc("GET /api/v1/system/docker-space", answer(func(r *http.Request) (any, error) { return s.apps.Space(r.Context()) }))
	s.mux.HandleFunc("POST /api/v1/system/docker-prune", s.withApps(func(w http.ResponseWriter, r *http.Request) {
		appError(w, s.apps.Prune(r.Context()), http.StatusNoContent)
	}))
	// The login for private images on ghcr.io. The token is write-only.
	// Not under /apps/, where it would hide an app of that name.
	s.mux.HandleFunc("GET /api/v1/system/github-login", s.withApps(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"user": s.apps.GitHubUser()})
	}))
	s.mux.HandleFunc("PUT /api/v1/system/github-login", s.withApps(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Token string `json:"token"`
		}
		if !decode(w, r, &body) {
			return
		}
		appError(w, s.apps.GitHubLogin(r.Context(), body.Token), http.StatusNoContent)
	}))
	s.mux.HandleFunc("DELETE /api/v1/system/github-login", s.withApps(func(w http.ResponseWriter, _ *http.Request) {
		appError(w, s.apps.GitHubLogout(), http.StatusNoContent)
	}))
}

// checkAppUpdates compares the apps' images with their registries (no
// download); the list then shows updateAvailable.
func (s *Server) checkAppUpdates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	err := s.apps.CheckUpdates(ctx)
	var refused *apps.RefusedError
	if errors.As(err, &refused) {
		writeError(w, http.StatusConflict, refused.Reason)
		return
	}
	resp := map[string]string{"checkedAt": s.apps.UpdateCheckedAt().Format(time.RFC3339)}
	if err != nil {
		resp["error"] = err.Error() // some registries did not answer; the rest is valid
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) updateAppImages(w http.ResponseWriter, r *http.Request) {
	appError(w, s.apps.ApplyUpdate(r.Context(), r.PathValue("name")), http.StatusAccepted)
}

func (s *Server) backupApps(w http.ResponseWriter, _ *http.Request) {
	s.runJob(w, "app-backup", func(ctx context.Context, report func(storage.Progress)) error {
		return s.apps.Backup(ctx, 0, func(line string) {
			report(storage.Progress{Indefinite: true, Message: line, LogLine: line})
		})
	})
}

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	if s.apps == nil {
		list(s.inv.Apps)(w, r)
		return
	}
	l, err := s.apps.List(r.Context())
	if err != nil {
		slog.Error("list apps", "err", err)
		writeError(w, http.StatusBadGateway, "Docker 엔진에서 앱 목록을 읽지 못했습니다")
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) withApps(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.apps == nil {
			writeError(w, http.StatusNotImplemented, "apps need a real storage array (snapraid backend)")
			return
		}
		h(w, r)
	}
}

// Compose files are small but larger than other request bodies.
const maxAppBody = 256 * 1024

type appBody struct {
	apps.Input
	Acknowledged bool `json:"acknowledged"`
	Update       bool `json:"update"` // check: for an existing app
}

func decodeApp(w http.ResponseWriter, r *http.Request) (appBody, bool) {
	var b appBody
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAppBody)).Decode(&b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return b, false
	}
	return b, true
}

func appError(w http.ResponseWriter, err error, ok int) {
	var refused *apps.RefusedError
	switch {
	case err == nil:
		w.WriteHeader(ok)
	case errors.As(err, &refused):
		writeError(w, http.StatusConflict, refused.Reason)
	case errors.Is(err, apps.ErrNotFound):
		writeError(w, http.StatusNotFound, "no such app")
	case errors.Is(err, apps.ErrBusy):
		writeError(w, http.StatusConflict, err.Error())
	default:
		slog.Error("app", "err", err)
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) checkApp(w http.ResponseWriter, r *http.Request) {
	b, ok := decodeApp(w, r)
	if !ok {
		return
	}
	rep, err := s.apps.Check(r.Context(), b.Input, b.Update)
	if err != nil {
		appError(w, err, 0)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// readAppForm turns a compose file being edited into the form's fields.
func readAppForm(w http.ResponseWriter, r *http.Request) {
	b, ok := decodeApp(w, r)
	if !ok {
		return
	}
	f, err := apps.ReadForm(b.Name, b.Compose)
	if err != nil {
		appError(w, err, 0)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) createApp(w http.ResponseWriter, r *http.Request) {
	b, ok := decodeApp(w, r)
	if !ok {
		return
	}
	appError(w, s.apps.Create(r.Context(), b.Input, b.Acknowledged), http.StatusAccepted)
}

func (s *Server) getApp(w http.ResponseWriter, r *http.Request) {
	in, err := s.apps.Get(r.PathValue("name"))
	if err != nil {
		appError(w, err, 0)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) updateApp(w http.ResponseWriter, r *http.Request) {
	b, ok := decodeApp(w, r)
	if !ok {
		return
	}
	b.Name = r.PathValue("name")
	appError(w, s.apps.Update(r.Context(), b.Input, b.Acknowledged), http.StatusAccepted)
}

func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) {
	removeData := r.URL.Query().Get("data") == "1"
	appError(w, s.apps.Delete(r.Context(), r.PathValue("name"), removeData), http.StatusAccepted)
}

func (s *Server) appLogs(w http.ResponseWriter, r *http.Request) {
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	text, err := s.apps.Logs(r.Context(), r.PathValue("name"), tail)
	if err != nil {
		appError(w, err, 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"log": text})
}

func (s *Server) setApp(running bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.apps != nil {
			appError(w, s.apps.SetRunning(r.Context(), r.PathValue("name"), running), http.StatusAccepted)
			return
		}
		err := s.inv.SetAppRunning(r.Context(), r.PathValue("name"), running)
		switch {
		case errors.Is(err, inventory.ErrNotFound):
			writeError(w, http.StatusNotFound, "no such app")
		case err != nil:
			slog.Error("set app state", "app", r.PathValue("name"), "err", err)
			writeError(w, http.StatusInternalServerError, "failed to change app state")
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// appTerminal connects the browser (xterm.js) to a shell in the app's
// container. Binary messages are keys, text messages "cols,rows".
func (s *Server) appTerminal(w http.ResponseWriter, r *http.Request) {
	// A GET that can change things: never for clients that may only read.
	if !s.trusted(r) && !s.loggedIn(r) {
		writeError(w, http.StatusForbidden, "login required")
		return
	}
	t, err := s.apps.Terminal(r.Context(), r.PathValue("name"))
	if err != nil {
		appError(w, err, 0)
		return
	}
	defer t.Close()
	ws, err := websocket.Accept(w, r, nil) // refuses other origins
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer t.Close()
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText {
				var cols, rows int
				if n, _ := fmt.Sscanf(string(data), "%d,%d", &cols, &rows); n == 2 && cols > 0 && rows > 0 {
					_ = t.Resize(cols, rows)
				}
			} else if _, err := t.Write(data); err != nil {
				return
			}
		}
	}()
	buf := make([]byte, 16<<10)
	for {
		n, err := t.Read(buf)
		if n > 0 && ws.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
			return
		}
		if err != nil {
			_ = ws.Close(websocket.StatusNormalClosure, "")
			return
		}
	}
}
