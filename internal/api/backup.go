package api

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/freeraid/freeraid/internal/backup"
)

// Settings backup and restore — docs/ko/design-settings.md §9. The upload
// is sent twice: once for the preview, once with ?apply=1.

func (s *Server) routeBackup() {
	with := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if s.backup == nil {
				writeError(w, http.StatusNotImplemented, "settings backup is only available on the installed OS")
				return
			}
			h(w, r)
		}
	}
	s.mux.HandleFunc("GET /api/v1/system/config-backup", with(func(w http.ResponseWriter, r *http.Request) {
		host, _ := os.Hostname()
		now := time.Now()
		var b bytes.Buffer
		if err := backup.Create(&b, filepath.Dir(s.backup.ConfigPath), r.URL.Query().Get("tls") == "1", backup.Manifest{Created: now, Hostname: host}); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Cache-Control", "no-store") // it holds secrets
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="freeraid-config-%s-%s.tar.gz"`, host, now.Format("20060102-1504")))
		_, _ = w.Write(b.Bytes())
	}))
	s.mux.HandleFunc("POST /api/v1/system/config-restore", with(func(w http.ResponseWriter, r *http.Request) {
		a, err := backup.Read(http.MaxBytesReader(w, r.Body, 16<<20))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		do := s.backup.Preview
		if r.URL.Query().Get("apply") == "1" {
			if s.jobs != nil {
				if j, running := s.jobs.Current(); running { // the restart would end it
					writeError(w, http.StatusConflict, "작업("+j.Kind+")이 실행 중입니다 — 끝난 뒤에 복원하세요")
					return
				}
			}
			do = s.backup.Restore
		}
		p, err := do(a)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, p)
	}))
}
