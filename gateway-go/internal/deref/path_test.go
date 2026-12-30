package deref

import "testing"

func TestExtract(t *testing.T) {
	doc := []byte(`{"items":[{"name":"alpha","tags":["x","y"]},{"name":"beta"}],"count":2,"ok":true}`)
	tests := []struct {
		name    string
		ctype   string
		path    string
		maxChar int
		want    string
		wantErr bool
	}{
		{name: "empty path returns whole", ctype: "json", path: "", want: string(doc)},
		{name: "top-level string", ctype: "json", path: ".items[0].name", want: "alpha"},
		{name: "leading key no dot", ctype: "json", path: "count", want: "2"},
		{name: "bool value", ctype: "json", path: ".ok", want: "true"},
		{name: "nested array element", ctype: "json", path: ".items[0].tags[1]", want: "y"},
		{name: "object re-serialized", ctype: "json", path: ".items[1]", want: `{"name":"beta"}`},
		{name: "max_chars caps", ctype: "json", path: ".items[0].name", maxChar: 3, want: "alp"},
		{name: "missing key errors", ctype: "json", path: ".nope", wantErr: true},
		{name: "index out of range errors", ctype: "json", path: ".items[9]", wantErr: true},
		{name: "key on non-object errors", ctype: "json", path: ".count.x", wantErr: true},
		{name: "path on text errors", ctype: "text", path: ".x", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Extract(doc, tt.ctype, tt.path, tt.maxChar)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("want error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("want %q, got %q", tt.want, got)
			}
		})
	}
}

func TestExtract_TextWholeWithCap(t *testing.T) {
	got, err := Extract([]byte("hello world"), "text", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello" {
		t.Fatalf("want capped text, got %q", got)
	}
}
