# 다른 NAS·OS 에서 넘어오기 (마이그레이션 도우미)

- 상태: **1·2단계 구현** (2026-11-23) — 단일 파일시스템 디스크, Synology SHR/Basic·mdadm 디스크에서 읽기 전용 복사
- 관련: [design-snapraid-backend.md](design-snapraid-backend.md) §7.1 (포맷 없이 가져오기)

## 1. 문제

freeRaid 어레이는 디스크마다 xfs·ext4·btrfs 파일시스템 하나를 쓴다. 이미 그런 디스크는 포맷 없이 **가져오기**(import)로 바로 쓸 수 있다. 그 밖의 디스크는 넣으려면 포맷해야 하므로, 데이터를 먼저 옮겨야 한다.

| 출처 | 디스크 형태 | 지금 가능한 것 |
|---|---|---|
| Windows PC | NTFS (또는 exFAT) 파티션 | **파일 가져오기 (복사)** |
| 외장 디스크·USB | exFAT, FAT32, NTFS | **파일 가져오기 (복사)** |
| Linux PC, 다른 SnapRAID, Unraid | xfs, ext4, btrfs | 포맷 없이 어레이로 가져오기, 또는 파일 가져오기 |
| macOS | APFS, HFS+ | 아직 안 됨 (APFS 는 리눅스에서 쓸 만한 드라이버가 없음) |
| Synology (SHR, Basic 포함), 리눅스 mdadm | md RAID + (LVM) + ext4/btrfs | **RAID 묶음 가져오기 (복사)** |
| QNAP | md RAID + LVM (+ QNAP 전용 캐시/씬 프로비저닝) | 일반 구성이면 같은 방식으로 될 수 있으나 미확인 |

## 2. 원칙

1. **원본은 절대 쓰지 않는다.** 항상 읽기 전용으로 마운트하고, 저널 재생도 막는다 (ext4 `noload`, xfs `norecovery`, btrfs `rescue=nologreplay`). 저널 재생은 "읽기 전용" 마운트여도 디스크에 쓴다.
2. 복사는 **중단해도 이어서** 된다 (rsync: 이미 같은 파일은 건너뜀).
3. 복사가 끝난 원본 디스크는 사용자가 직접 확인한 뒤, 원하면 어레이에 추가(포맷)한다. 도우미가 원본을 지우는 일은 없다.

## 3. 1단계: 파일 가져오기 (`copy-in`)

SnapRAID 어레이가 동작 중일 때, 어레이에 속하지 않은 디스크의 파티션 하나를 골라 풀의 폴더로 복사한다.

```
계획: 디스크 X 파티션 1 (ntfs "DATA", 3.9 TB) → /mnt/user/imported-DATA
 1. 읽기 전용 마운트 → /mnt/import/sdX1 (임시 systemd 마운트 유닛)
 2. 공간 확인: 원본 사용량 ≤ 풀 여유 공간
 3. rsync -rlt --partial (진행률·속도·남은 시간 표시)
    제외: System Volume Information, $RECYCLE.BIN, pagefile.sys, hiberfil.sys,
          swapfile.sys, .Trashes, .Spotlight-V100, .fseventsd, lost+found
 4. 마운트 해제
```

- 지원 파일시스템: ntfs (커널 `ntfs3`), exfat, vfat, ext2/3/4, xfs, btrfs
- 대상 폴더 이름은 기본 `imported-<라벨 또는 파티션 이름>`, 바꿀 수 있음. 이미 있으면 그 안으로 이어서 복사
- 폴더는 풀의 배치 정책(`mspmfs`)을 따른다. 새 폴더를 한 디스크에 만들고 그 안의 파일도 같은 디스크에 두다가, 그 디스크가 `min_free` 아래로 차면 다른 디스크에 같은 폴더를 만들어 이어서 담는다
- 복사한 파일은 다음 동기화부터 보호된다 → 완료 안내에 "동기화하세요"

## 4. 2단계: Synology·mdadm 디스크 (구현)

Synology 디스크는 단일 디스크 "Basic" 볼륨도 md RAID1(+ SHR 이면 LVM) 위에 ext4/btrfs 가 있다. 파티션 1·2 는 DSM 시스템·스왑, 데이터는 파티션 3(이후)의 `linux_raid_member` 다.

1. `mdadm --assemble --readonly` 로 md 장치 조립 (RAID1/5/6 은 디스크 일부만으로도 조립 가능)
2. SHR 이면 `vgchange -ay` + LV 를 읽기 전용으로 활성화
3. ext4/btrfs 를 1단계와 같은 옵션으로 읽기 전용 마운트 → 같은 복사 흐름
4. 해제: 언마운트 → LV 비활성화 → `mdadm --stop`

필요: 이미지에 mdadm, lvm2 추가. **Synology btrfs 는 새 리눅스 커널에서 읽기 전용으로도 안 열릴 수 있다** (§5). 실제 디스크로 확인 필요. 디스크가 여러 장인 SHR 은 **전부 동시에** 연결해야 하므로, 새 어레이용 디스크와 합쳐 포트가 부족할 수 있다 → 안내 문서.

**구현 (`copy-in` 의 `{"raid": "<호스트>"}`):**

- 탐색: 어레이에 속하지 않은 디스크의 `linux_raid_member` 파티션 중 번호 3 이상(1 = DSM 시스템, 2 = 스왑 제외)을 `mdadm --examine --export` 로 읽어, 이름의 호스트 부분(`DiskStation:2` → `DiskStation`)으로 묶는다. RAID 레벨별 최소 디스크 수(RAID5 = N-1, RAID6 = N-2, RAID1 = 1)에 못 미치면 "디스크 부족" 으로 표시. `GET /api/v1/storage/import-sources`
- 조립: `mdadm --assemble --readonly --run /dev/md/frimportN --uuid=…` (빠진 디스크가 있어도 레벨이 허용하면 조립)
- LVM: 장치 필터를 `/dev/md*` 로 제한, `metadata_read_only = 1`, `read_only_volume_list = [VG]` 로 `vgchange -ay` → LV 는 읽기 전용
- 볼륨마다 읽기 전용 마운트 → `<폴더>/<LV 이름>` 으로 rsync. DSM 폴더 제외: `@eaDir`, `#recycle`, `#snapshot`, 최상위 `@*`
- 정리는 실패해도 항상: 언마운트 → `vgchange -an` → `mdadm --stop`
- **이미지에서 자동 조립·활성화 끔:** `/etc/mdadm/mdadm.conf` 에 `AUTO -all`, `/etc/default/mdadm` 의 `INITRDSTART='none'`, udev 규칙 `64-md-raid-assembly.rules`·`69-lvm*.rules` 를 빈 파일로 덮어씀, initrd 에서도 해당 규칙 제거, mdmonitor·mdcheck·lvm2-monitor 끔. `event_activation` 은 기본값(1) 유지 — 0 으로 하면 lvm2-activation-generator 가 부팅 때 모든 VG 를 켠다
- **VM 에서 확인:** 크기가 다른 디스크 3개(2/3/3 GB)로 DSM 과 같은 구조(파티션 1 시스템 RAID1 0.90, 파티션 5 RAID5, 파티션 6 RAID1, LVM vg1000, btrfs + 하위 볼륨)를 만들어 복사 → 파일 체크섬 일치, DSM 폴더 제외, 정리 후 md·LVM 흔적 없음, **RAID 헤더 이벤트 수 변화 없음**(원본에 쓰지 않음). 2 GB 디스크를 뺀 성능 저하 상태(RAID5 2/3)에서도 조립·복사되고 남은 디스크의 이벤트 수도 그대로. 디스크를 꽂은 채 udev add 이벤트·재부팅해도 아무것도 조립되지 않음. **진짜 Synology 디스크로는 아직 확인 안 함**
- **VM 에서 배운 것:** mdadm 4.4 는 `--name=DiskStation:2` 처럼 콜론이 든 이름으로 *만들기*를 거부한다 ("Not POSIX compatible"). 실제 Synology 헤더에는 그런 이름이 있으므로 읽기에는 영향 없음. 테스트에서는 `--homehost=DiskStation --name=2` 로 같은 헤더를 만든다

## 5. SHR 디스크를 포맷 없이 이어 쓰기 (1단계 구현)

목표: Synology/헤놀로지의 SHR 디스크를 복사·포맷 없이 freeRaid 의 데이터 디스크로 쓰고, 원하면 DSM 으로 돌아갈 수 있게 한다.

**볼륨의 파일시스템이 가른다.** DSM 의 저장소 관리자에서 볼륨의 파일 시스템으로 확인한다.

| 파일시스템 | 이어 쓰기 |
|---|---|
| ext4 | 가능해 보임. 실제 디스크에서 1단계로 먼저 확인 |
| btrfs | 1단계로 확인. Synology 가 고친 btrfs 라 일반 커널이 `invalid root flags` 로 마운트를 거부한 사례가 있고(Ubuntu 22.04 커널 5.19), 성공 보고는 옛 커널이나 고친 모듈로 **읽기 전용**뿐. 공유 폴더가 하위 볼륨이라 SnapRAID 도 건너뛴다 |

새 mdadm 이 DSM 의 RAID 정보를 못 다룬다는 보고도 있다. VM 시험은 mdadm 4.4 로 만든 RAID 라 이 문제를 재현하지 못한다.

**1단계 — 열리는지 확인 (`internal/shr`, 디스크 화면의 "열리는지 확인"):** 어레이가 없어도 된다.
1. RAID 를 조립하지 않고, 데이터가 시작하는 위치부터 읽기 전용 loop 장치로 연결한다 (디스크 하나짜리 SHR = 멤버 하나인 RAID1). 커널이 원본에 쓸 수 없다
2. LVM 을 읽기 전용으로 활성화하고, 그 위에 RAM 에만 쓰는 겹층(dm-snapshot)을 올린다
3. btrfs 면 일반 커널이 모르는 root·inode 표시를 겹층에서만 지운다
4. 폴더와 파일 일부를 읽고, 쓰기도 겹층에서 시험한 뒤 모두 버린다

VM 에서 커널이 거부하는 표시를 넣은 btrfs 로 확인: 읽기·쓰기 성공, 원본 디스크 체크섬 같음 (`e2e-shr-try.sh`). **진짜 Synology 디스크로는 아직 확인 안 함**

**2단계 — 이어 쓰기 (구현 전. 1단계가 실제 디스크에서 성공한 뒤):** btrfs 는 표시를 실제 디스크에서 지우거나 켤 때마다 겹층을 써야 하고, 공유 폴더(하위 볼륨)마다 SnapRAID 데이터 위치를 따로 잡아야 한다.
1. 설정의 데이터 슬롯에 디스크 대신 RAID UUID 와 볼륨을 적는다
2. 어레이 시작: 그 RAID 만 조립 → 그 볼륨 그룹만 활성화 → `/mnt/disk1` 에 마운트. 정지는 반대 순서
3. 파티션·RAID·LVM 구조는 바꾸지 않는다. 파티션 1·2(DSM)도 건드리지 않으므로 헤놀로지 USB 로 다시 부팅할 수 있어야 한다
4. `@eaDir`, `#recycle`, `@` 로 시작하는 폴더는 공유에서 숨기고 패리티에서 뺀다
5. DSM 의 파일 소유자 번호와 공유 권한을 맞춘다 (기존 파일을 바꾸지 않는 방법으로)
6. 이 디스크는 포맷 대상 목록에서 뺀다

## 6. 나중에

- 디스크 단위가 아닌 **네트워크로 가져오기** (기존 NAS 의 SMB 공유에서 rsync) — 디스크를 옮기지 않아도 되므로 Synology 사용자에게 가장 쉬운 길일 수 있다
- 가져온 뒤 원본 디스크를 어레이에 추가하는 마법사 연결 ("이 디스크도 어레이에 넣기")
