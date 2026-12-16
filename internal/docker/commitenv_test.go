package docker

import (
	"slices"
	"strings"
	"testing"
)

const runtimeSecret = "AW-RUNTIME-SECRET-MARKER"

func TestEnvRestoreChanges(t *testing.T) {
	env := CommitEnv{
		Container: []string{
			"PATH=/usr/bin",                // same as the image: left alone
			"OVER=" + runtimeSecret,        // overrides the image: restored
			"SECRET=" + runtimeSecret,      // not in the image: emptied
			"EMPTYIMG=" + runtimeSecret,    // image has it empty: restored to empty
			"KEPT=" + runtimeSecret,        // caller sets it itself
			"WITH_EQ=a=b=" + runtimeSecret, // value with '=' still parses
		},
		Image: []string{
			"PATH=/usr/bin",
			"OVER=image value",
			"EMPTYIMG=",
			"WITH_EQ=x=y",
		},
	}
	got, err := EnvRestoreChanges(env, func(k string) bool { return k == "KEPT" })
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`ENV EMPTYIMG=""`,
		`ENV OVER="image value"`,
		`ENV SECRET=""`,
		`ENV WITH_EQ="x=y"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("changes =\n%q\nwant\n%q", got, want)
	}
	for _, c := range got {
		if strings.Contains(c, runtimeSecret) {
			t.Errorf("a runtime value went into a commit change: %q", c)
		}
	}
}

func TestEnvRestoreChanges_Errors(t *testing.T) {
	tests := []struct {
		name string
		env  CommitEnv
	}{
		{"malformed container entry", CommitEnv{Container: []string{"NOEQUALS-SECRET"}}},
		{"malformed image entry", CommitEnv{Container: []string{"A=1"}, Image: []string{"=x-SECRET"}}},
		{"image value with a line break", CommitEnv{Container: []string{"A=1"}, Image: []string{"A=line1-SECRET\nline2"}}},
		{"unwritable name", CommitEnv{Container: []string{"A B=1-SECRET"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := EnvRestoreChanges(tt.env, nil)
			if err == nil {
				t.Fatal("expected an error")
			}
			// Values can be secrets; errors may name a variable but never its value.
			if strings.Contains(err.Error(), "SECRET") {
				t.Errorf("error leaks a value: %v", err)
			}
		})
	}
}

func TestEnvChange(t *testing.T) {
	tests := []struct{ value, want string }{
		{"", `ENV K=""`},
		{"has space", `ENV K="has space"`},
		{`quote"in`, `ENV K="quote\"in"`},
		{`back\slash`, `ENV K="back\\slash"`},
		{"dollar $HOME", `ENV K="dollar \$HOME"`},
		{"eq=sign", `ENV K="eq=sign"`},
		{"single'q", `ENV K="single'q"`},
		{"  lead and trail  ", `ENV K="  lead and trail  "`},
		{"#hash", `ENV K="#hash"`},
	}
	for _, tt := range tests {
		got, err := EnvChange("K", tt.value)
		if err != nil {
			t.Errorf("EnvChange(%q): %v", tt.value, err)
			continue
		}
		if got != tt.want {
			t.Errorf("EnvChange(%q) = %s, want %s", tt.value, got, tt.want)
		}
	}
	for _, v := range []string{"a\nb", "a\rb"} {
		if _, err := EnvChange("K", v); err == nil {
			t.Errorf("EnvChange(%q) should fail", v)
		}
	}
}

func TestParseContainerdImageStore(t *testing.T) {
	tests := []struct {
		name    string
		out     string
		want    bool
		wantErr bool
	}{
		// Docker 29.4.2 (CI amd64 runner)
		{"containerd", `[["driver-type","io.containerd.snapshotter.v1"]]` + "\n", true, false},
		// Docker 28.0.4 overlay2 (CI arm64 runner)
		{"classic", `[["Backing Filesystem","extfs"],["Supports d_type","true"],["Using metacopy","false"],["Native Overlay Diff","false"],["userxattr","false"]]`, false, false},
		{"empty", `[]`, false, false},
		{"null", `null`, false, false},
		{"other driver-type", `[["driver-type","something.else"]]`, false, false},
		{"not json", `overlay2`, false, true},
		{"wrong shape", `{"driver-type":"io.containerd.snapshotter.v1"}`, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseContainerdImageStore([]byte(tt.out))
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("got %v, %v; want %v, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestRuntimeEnvNames(t *testing.T) {
	got, err := RuntimeEnvNames(CommitEnv{
		Container: []string{"PATH=/usr/bin", "OVER=run", "NEW=x", "SAME=1"},
		Image:     []string{"PATH=/usr/bin", "OVER=img", "SAME=1", "GONE=1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"NEW", "OVER"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if _, err := RuntimeEnvNames(CommitEnv{Container: []string{"=SECRET"}}); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("malformed entry: err = %v", err)
	}
}
