package api

import (
	"net/http"
	"strings"

	"github.com/freeraid/freeraid/internal/logkeep"
	"github.com/freeraid/freeraid/internal/sysexec"
)

// System logs on the settings page. They live in RAM: since the last boot.

var logSources = map[string][]string{
	"all":      {"-p", "info"},
	"errors":   {"-p", "warning"},
	"freeraid": {"-u", "freeraidd.service"},
	"shares":   {"-u", "smbd.service", "-u", "wsdd2.service", "-u", "avahi-daemon.service"},
	"apps":     {"-u", "docker.service", "-u", "containerd.service"},
	"vms":      {"-u", "freeraid-vm*"},
	"network":  {"-u", "systemd-networkd.service", "-u", "systemd-resolved.service"},
	"kernel":   {"-k"},
}

func (s *Server) routeLogs() {
	s.mux.HandleFunc("GET /api/v1/system/logs", func(w http.ResponseWriter, r *http.Request) {
		if s.netconf == nil { // the developer's own journal is not ours to show
			writeError(w, http.StatusNotImplemented, "logs are only available on the installed OS")
			return
		}
		if r.URL.Query().Get("source") == "saved" && s.logs != nil {
			writeJSON(w, http.StatusOK, map[string]string{"log": s.logs.Tail(500)})
			return
		}
		src, ok := logSources[r.URL.Query().Get("source")]
		if !ok {
			writeError(w, http.StatusBadRequest, "unknown log source")
			return
		}
		args := append([]string{"-b", "-n", "500", "-o", "json", logkeep.Fields, "--no-pager", "-q"}, src...)
		res, err := sysexec.Run(r.Context(), "journalctl", args...)
		if err == nil && res.ExitCode != 0 && strings.Contains(string(res.Output), "No data available") {
			writeJSON(w, http.StatusOK, map[string]string{"log": ""}) // no VM ran since the boot
			return
		}
		if err != nil || res.ExitCode != 0 {
			writeError(w, http.StatusInternalServerError, "로그를 읽을 수 없습니다: "+strings.TrimSpace(string(res.Output)))
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"log": logkeep.Format(res.Output)})
	})
}
