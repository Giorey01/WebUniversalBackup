package service

import (
	"reflect"
	"testing"
)

func TestCurrentFiles(t *testing.T) {
	got := currentFiles("/data/staging/u1", []string{"/data/staging/u1/Foto/a.jpg", "/etc/passwd", "./Video/b.mp4", "/data/staging/u1", "c.txt", "d.txt"})
	want := []string{"Foto/a.jpg", "Video/b.mp4", "c.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
