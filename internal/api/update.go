package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
)

func (s *Server) routeUpdate() {
	s.mux.HandleFunc("GET /api/v1/system/update", s.withUpdate(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.update.Status())
	}))
	s.mux.HandleFunc("POST /api/v1/system/update/check", s.withUpdate(func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.update.Check(r.Context()); err != nil {
			slog.Warn("update check", "err", err)
		}
		writeJSON(w, http.StatusOK, s.update.Status()) // the error is in checkError
	}))
	s.mux.HandleFunc("POST /api/v1/system/update/stage", s.withUpdate(func(w http.ResponseWriter, r *http.Request) {
		st := s.update.Status()
		if st.Disabled != "" || st.Available == nil {
			writeError(w, http.StatusConflict, "받을 업데이트가 없습니다 — 먼저 확인하세요")
			return
		}
		rel := *st.Available
		s.runJob(w, "update", func(ctx context.Context, report func(storage.Progress)) error {
			return s.update.Stage(ctx, rel, report)
		})
	}))
	s.mux.HandleFunc("POST /api/v1/system/update/unstage", s.withUpdate(func(w http.ResponseWriter, _ *http.Request) {
		if err := s.update.Unstage(); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.update.Status())
	}))
	s.mux.HandleFunc("POST /api/v1/system/update/rollback", s.withUpdate(func(w http.ResponseWriter, _ *http.Request) {
		if err := s.update.Rollback(); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.update.Status())
	}))
	s.mux.HandleFunc("POST /api/v1/system/reboot", s.power(func() func() { return s.reboot }, "rebooting", "다시 시작하세요"))
	s.mux.HandleFunc("POST /api/v1/system/shutdown", s.power(func() func() { return s.shutdown }, "shutting down", "종료하세요"))
}

// power answers first, then reboots or powers off; refused while a job
// (sync, rebuild, ...) runs.
func (s *Server) power(fn func() func(), status, verb string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		f := fn()
		if f == nil {
			writeError(w, http.StatusNotImplemented, status+" is not available")
			return
		}
		if s.jobs != nil {
			if j, running := s.jobs.Current(); running {
				writeError(w, http.StatusConflict, "작업("+j.Kind+")이 실행 중입니다 — 끝난 뒤에 "+verb)
				return
			}
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"status": status})
		go func() {
			time.Sleep(time.Second) // let the answer reach the browser
			f()
		}()
	}
}

func (s *Server) withUpdate(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.update == nil {
			writeError(w, http.StatusNotImplemented, "updates are not available")
			return
		}
		h(w, r)
	}
}
