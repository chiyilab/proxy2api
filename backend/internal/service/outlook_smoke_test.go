package service

import (
	"path/filepath"
	"testing"

	"github.com/cyi-cc/proxy2api/backend/internal/config"
	"github.com/cyi-cc/proxy2api/backend/internal/dto"
	"github.com/cyi-cc/proxy2api/backend/internal/platform"
)

func TestOutlookSmoke(t *testing.T) {
	cfg := &config.Config{
		SQLitePath: filepath.Join(t.TempDir(), "test.db"),
		JWTSecret:  "test-jwt",
		DataSecret: "test-data-secret",
	}
	db := &platform.DB{Cfg: cfg}
	if err := db.New(); err != nil {
		t.Fatal(err)
	}
	svc := &OutlookSvc{DB: db, Cfg: cfg}
	raw := "A@Outlook.com----p1----client-1----rt-1\n" +
		"a@outlook.com----p1----client-1----rt-1\n" +
		"b@outlook.com----p2----client-2----rt-2\n" +
		"bad-line\n" +
		"c@outlook.com----p3----client-3----"
	res, err := svc.Import(dto.OutlookImportDto{Raw: raw})
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 2 || res.Skipped != 3 {
		t.Fatalf("import=%+v want imported=2 skipped=3", res)
	}
	list, err := svc.List(dto.OutlookListDto{})
	if err != nil {
		t.Fatal(err)
	}
	if list.Total != 2 || list.Counts.Verifying != 2 {
		t.Fatalf("list=%+v", list)
	}
	if list.Items[0].RtLen != 4 || list.Items[1].RtLen != 4 {
		t.Fatalf("rtLen not decrypted: %+v", list.Items)
	}
	status, err := (&RegSvc{DB: db, Cfg: cfg}).Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.PoolTotal != 2 || status.Workers < 1 {
		t.Fatalf("status=%+v", status)
	}
	if err := svc.Reset(dto.OutlookIdsDto{Ids: []int64{list.Items[0].Id}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(dto.OutlookIdDto{Id: list.Items[0].Id}); err != nil {
		t.Fatal(err)
	}
}
