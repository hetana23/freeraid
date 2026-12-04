package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const sampleSnapRAID = `
storage:
  backend: snapraid
  snapraid:
    parity: [scsi-3600224804970dc5c79b7673c6eca18a5]
    data:
      - { slot: disk1, id: scsi-36002248051ef877a1a0fe8534c3ce1b4 }
      - { slot: disk2, id: scsi-360022480773a33622b14776fb2d20436 }
`

func TestSnapRAIDSectionParsesWithDefaults(t *testing.T) {
	cfg := Default()
	if err := yaml.Unmarshal([]byte(sampleSnapRAID), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	s := cfg.Storage.SnapRAID.WithDefaults()
	if s.Schedule.Sync != "0 3 * * *" || s.Schedule.ScrubPercent != 8 || s.Safety.MaxDeletedBeforeSync != 50 {
		t.Errorf("schedule/safety defaults: %+v %+v", s.Schedule, s.Safety)
	}
	if s.Pool.Mount != "/mnt/user" || s.Pool.CreatePolicy != "mspmfs" || s.Filesystem != "xfs" || !s.AutostartEnabled() {
		t.Errorf("defaults not applied: %+v", s)
	}
}

func TestSnapRAIDValidation(t *testing.T) {
	ok := SnapRAIDConfig{Parity: []string{"ata-P"}, Data: []DataSlot{{Slot: "disk1", ID: "ata-A"}}}
	cases := map[string]struct {
		mutate func(*SnapRAIDConfig)
		want   string
	}{
		"no data":         {func(s *SnapRAIDConfig) { s.Data = nil }, "data disk is required"},
		"seven parity":    {func(s *SnapRAIDConfig) { s.Parity = []string{"a", "b", "c", "d", "e", "f", "g"} }, "at most 6"},
		"bad slot":        {func(s *SnapRAIDConfig) { s.Data[0].Slot = "media" }, "disk1..disk99"},
		"duplicate slot":  {func(s *SnapRAIDConfig) { s.Data = append(s.Data, DataSlot{Slot: "disk1", ID: "ata-B"}) }, "listed twice"},
		"disk used twice": {func(s *SnapRAIDConfig) { s.Data[0].ID = "ata-P" }, "already used by parity1"},
		"partition id":    {func(s *SnapRAIDConfig) { s.Data[0].ID = "ata-A-part1" }, "whole-disk"},
		"path in id":      {func(s *SnapRAIDConfig) { s.Data[0].ID = "../../sda" }, "whole-disk"},
		"pool outside":    {func(s *SnapRAIDConfig) { s.Pool.Mount = "/srv/x" }, "under /mnt/"},
		"pool with comma": {func(s *SnapRAIDConfig) { s.Pool.Mount = "/mnt/a,b" }, "under /mnt/"},
		"bad policy":      {func(s *SnapRAIDConfig) { s.Pool.CreatePolicy = "rand" }, "create_policy"},
		"bad min free":    {func(s *SnapRAIDConfig) { s.Pool.MinFree = "lots" }, "min_free"},
		"bad fs":          {func(s *SnapRAIDConfig) { s.Filesystem = "ntfs" }, "filesystem"},
		"newline exclude": {func(s *SnapRAIDConfig) { s.Exclude = []string{"a\nparity /x"} }, "exclude"},
		"bad cron":        {func(s *SnapRAIDConfig) { s.Schedule.Sync = "every night" }, "cron expression"},
		"scrub pct":       {func(s *SnapRAIDConfig) { s.Schedule.ScrubPercent = 120 }, "scrub_percent"},
	}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := ok
			s.Data = append([]DataSlot(nil), ok.Data...)
			c.mutate(&s)
			err := s.Validate()
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to mention %q", err, c.want)
			}
		})
	}
}

func TestNoParityIsAllowed(t *testing.T) {
	s := SnapRAIDConfig{Data: []DataSlot{{Slot: "disk1", ID: "ata-A"}}}
	if err := s.Validate(); err != nil {
		t.Fatalf("a single data disk without parity must be valid: %v", err)
	}
	if s.Protected() {
		t.Error("no parity means not protected")
	}
}

func TestScheduleOff(t *testing.T) {
	s := SnapRAIDConfig{Parity: []string{"ata-P"}, Data: []DataSlot{{Slot: "disk1", ID: "ata-A"}},
		Schedule: Schedule{Sync: ScheduleOff, Scrub: ScheduleOff}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestSnapRAIDBackendRequiresSection(t *testing.T) {
	cfg := Default()
	cfg.Storage.Backend = "snapraid"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error without storage.snapraid")
	}
}
