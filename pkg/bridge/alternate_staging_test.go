package bridge

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStagedWholeRecognizesExportOneLibraryDB(t *testing.T) {
	dir := t.TempDir()
	// A PMAI ANLZ payload must NOT validate as exportOneLibrary.db (it would have
	// passed the default ANLZ branch before exportonelibrary.db was added).
	anlz := make([]byte, 28)
	copy(anlz[0:4], "PMAI")
	anlz[7] = 28
	anlz[11] = 28
	tmp := filepath.Join(dir, ".staged.tmp")
	if err := os.WriteFile(tmp, anlz, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "exportOneLibrary.db")
	if stagedWholeCtxKeys(context.Background(), tmp, dst, nil) {
		t.Fatal("stagedWholeCtxKeys accepted PMAI ANLZ bytes as exportOneLibrary.db")
	}
	real := setupPhantomTestStick(t, nil).onePath
	if !stagedWholeCtxKeys(context.Background(), real, dst, nil) {
		t.Fatal("complete OneLibrary snapshot rejected")
	}
}
