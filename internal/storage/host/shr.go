package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/shr"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/arrayconf"
)

// OpKeepSHR uses a Synology disk as it is, as the only data disk of a new
// array — docs/ko/design-migration.md §5.
const OpKeepSHR = "keep-shr"

// KeepSHRParams selects the disk by its by-id name.
type KeepSHRParams struct {
	ID string `json:"id"`
}

func (b *Backend) synologyDisk(ctx context.Context, params json.RawMessage) (storage.Disk, error) {
	var kp KeepSHRParams
	if err := json.Unmarshal(params, &kp); err != nil {
		return storage.Disk{}, errors.New(`params must be {"id": "..."}`)
	}
	disks, err := b.lister.List(ctx)
	if err != nil {
		return storage.Disk{}, err
	}
	for _, d := range disks {
		if d.ID == kp.ID {
			_, err := shr.DataPartition(d)
			return d, err
		}
	}
	return storage.Disk{}, errors.New("디스크를 찾을 수 없습니다")
}

func (b *Backend) planKeepSHR(ctx context.Context, params json.RawMessage) (storage.Plan, error) {
	if !b.setup.Writable {
		return storage.Plan{}, &storage.RefusedError{Reason: arrayconf.NotWritable}
	}
	d, err := b.synologyDisk(ctx, params)
	if err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: "이어 쓸 수 없습니다: " + err.Error()}
	}
	fp, err := b.Fingerprint(ctx)
	if err != nil {
		return storage.Plan{}, err
	}
	return storage.Plan{
		Op: OpKeepSHR, Fingerprint: fp,
		Title: "시놀로지 디스크 이어 쓰기",
		Steps: []storage.Step{
			{Title: fmt.Sprintf("%s (%s, %s)가 열리는지 먼저 시험합니다. 실패하면 디스크를 바꾸지 않고 멈춥니다", d.Name, d.Model, gb(d.SizeBytes))},
			{Title: "시놀로지 전용 표시를 디스크에서 지웁니다. 파일은 바뀌지 않습니다"},
			{Title: "파일을 그대로 둔 채 freeRaid 에 연결합니다. 포맷하지 않습니다"},
		},
		Warnings: []string{
			"패리티로 보호할 수 없습니다. 디스크가 고장 나면 파일을 잃습니다",
			"헤놀로지로 다시 켜도 파일이 보이지만, 사용자별 용량 제한은 다시 설정해야 할 수 있습니다",
		},
		Confirm: "다시 구할 수 없는 파일은 다른 곳에 복사해 두었습니다",
	}, nil
}

func (b *Backend) applyKeepSHR(ctx context.Context, p storage.Plan, report func(storage.Progress)) error {
	d, err := b.synologyDisk(ctx, p.Params)
	if err != nil {
		return err
	}
	owner, err := shr.Try(ctx, b.run, d, report)
	if err != nil {
		return err
	}
	const slot = "disk1"
	sc := config.SnapRAIDConfig{Data: []config.DataSlot{{Slot: slot, ID: d.ID, SHR: &config.SHRSlot{Owner: owner}}}}
	if err := sc.Validate(); err != nil {
		return err
	}
	if err := shr.Open(ctx, b.run, d, slot, true, report); err != nil {
		return err
	}
	if err := b.saveAndRestart(sc, report); err != nil {
		return errors.Join(err, shr.Close(context.WithoutCancel(ctx), b.run, slot))
	}
	m := "연결했습니다. 공유 화면에서 시놀로지와 같은 이름으로 공유 폴더를 만들면 파일이 보입니다"
	report(storage.Progress{Percent: 100, Message: m, LogLine: m})
	return nil
}
