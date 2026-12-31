package product

import "testing"

func TestPlazaSafeUploadName(t *testing.T) {
	if got := plazaSafeUploadName("note.txt"); got != "note.txt" {
		t.Fatalf("plain name: %s", got)
	}
	if got := plazaSafeUploadName(`C:\tmp\shot.png`); got != "shot.png" {
		t.Fatalf("windows path: %s", got)
	}
	if got := plazaSafeUploadName("../secret.txt"); got != "secret.txt" {
		t.Fatalf("traversal: %s", got)
	}
	if got := plazaSafeUploadName(""); got != "粘贴图片.png" {
		t.Fatalf("empty: %s", got)
	}
}

func TestPlazaUploadErrorHidesRawNotFound(t *testing.T) {
	if got := plazaUploadError([]byte(`{"error":"not found"}`)); got != "上传失败，请重试" {
		t.Fatalf("got %s", got)
	}
	if got := plazaUploadError([]byte(`{"detail":"文件是空的"}`)); got != "文件是空的" {
		t.Fatalf("got %s", got)
	}
}
