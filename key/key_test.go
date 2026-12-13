package key

import (
	"strings"
	"testing"
)

const testBuildID = "cafebabedeadbeef0123456789abcdef00112233"

func TestKind_String(t *testing.T) {
	tests := map[Kind]string{
		KindDebugInfo:  "debuginfo",
		KindExecutable: "executable",
		KindSource:     "source",
		KindSection:    "section",
	}
	for k, want := range tests {
		if got := k.String(); got != want {
			t.Errorf("Kind(%d).String() = %q, want %q", int(k), got, want)
		}
	}

	unknown := Kind(99).String()
	if !strings.Contains(unknown, "99") {
		t.Errorf("Kind(99).String() = %q, want to contain %q", unknown, "99")
	}
}

func TestKey_ConstructorsLowercaseBuildID(t *testing.T) {
	mixed := "AaBbCcDd"
	want := "aabbccdd"
	cases := []struct {
		name string
		key  Key
	}{
		{"debuginfo", DebugInfo(mixed)},
		{"executable", Executable(mixed)},
		{"source", Source(mixed, "/x")},
		{"section", Section(mixed, ".text")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.key.BuildID(); got != want {
				t.Errorf("BuildID() = %q, want %q", got, want)
			}
		})
	}
}

func TestKey_Accessors(t *testing.T) {
	cases := []struct {
		name      string
		key       Key
		wantKind  Kind
		wantBuild string
		wantQual  string
	}{
		{"debuginfo", DebugInfo(testBuildID), KindDebugInfo, testBuildID, ""},
		{"executable", Executable(testBuildID), KindExecutable, testBuildID, ""},
		{"source", Source(testBuildID, "/usr/src/main.c"), KindSource, testBuildID, "/usr/src/main.c"},
		{"section", Section(testBuildID, ".text"), KindSection, testBuildID, ".text"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.key.Kind(); got != tc.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tc.wantKind)
			}
			if got := tc.key.BuildID(); got != tc.wantBuild {
				t.Errorf("BuildID() = %q, want %q", got, tc.wantBuild)
			}
			if got := tc.key.Qualifier(); got != tc.wantQual {
				t.Errorf("Qualifier() = %q, want %q", got, tc.wantQual)
			}
		})
	}
}

func TestKey_Equality(t *testing.T) {
	if DebugInfo(strings.ToUpper(testBuildID)) != DebugInfo(testBuildID) {
		t.Error("differently-cased BuildIDs must produce equal keys")
	}
	if DebugInfo(testBuildID) == Executable(testBuildID) {
		t.Error("different kinds must produce unequal keys")
	}
	if Source(testBuildID, "/a") == Source(testBuildID, "/b") {
		t.Error("different qualifiers must produce unequal keys")
	}
}

func TestKey_MapKey(t *testing.T) {
	m := map[Key]string{
		DebugInfo(testBuildID):        "di",
		Executable(testBuildID):       "ex",
		Source(testBuildID, "/a"):     "src",
		Section(testBuildID, ".text"): "sec",
	}
	if got := m[DebugInfo(testBuildID)]; got != "di" {
		t.Errorf("map lookup = %q, want %q", got, "di")
	}
	if len(m) != 4 {
		t.Errorf("map length = %d, want 4", len(m))
	}
}

func TestKey_String(t *testing.T) {
	cases := []struct {
		key  Key
		want string
	}{
		{DebugInfo(testBuildID), testBuildID + "/debuginfo"},
		{Executable(testBuildID), testBuildID + "/executable"},
		{Source(testBuildID, "/usr/src/main.c"), testBuildID + "/source//usr/src/main.c"},
		{Section(testBuildID, ".text"), testBuildID + "/section/.text"},
	}
	for _, tc := range cases {
		if got := tc.key.String(); got != tc.want {
			t.Errorf("String() = %q, want %q", got, tc.want)
		}
	}
}

func TestKey_Validate(t *testing.T) {
	tests := []struct {
		name      string
		key       Key
		wantError bool
	}{
		{"debuginfo", DebugInfo(testBuildID), false},
		{"executable", Executable(testBuildID), false},
		{"source absolute", Source(testBuildID, "/usr/src/main.c"), false},
		{"section simple", Section(testBuildID, ".text"), false},
		{"section with slash", Section(testBuildID, ".rela/.text"), false},

		{"zero value", Key{}, true},
		{"empty build ID", DebugInfo(""), true},
		{"odd build ID", DebugInfo("abc"), true},
		{"non-hex build ID", DebugInfo("aabbggdd"), true},
		{"build ID with space", DebugInfo("aabb ccdd"), true},
		{"build ID with newline", DebugInfo("aabb\nccdd"), true},
		{"build ID with slash", DebugInfo("../../etc"), true},

		{"source empty path", Source(testBuildID, ""), true},
		{"source relative", Source(testBuildID, "usr/src/main.c"), true},
		{"source dot segment", Source(testBuildID, "/a/./b"), true},
		{"source dot-dot segment", Source(testBuildID, "/a/../b"), true},
		{"source empty segment", Source(testBuildID, "/a//b"), true},
		{"source trailing slash", Source(testBuildID, "/a/b/"), true},
		{"source just slash", Source(testBuildID, "/"), true},

		{"section empty name", Section(testBuildID, ""), true},
		{"section dot", Section(testBuildID, "."), true},
		{"section dot-dot", Section(testBuildID, ".."), true},
		{"section null byte", Section(testBuildID, ".text\x00"), true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.key.Validate()
			if tc.wantError && err == nil {
				t.Errorf("Validate() = nil, want error")
			}
			if !tc.wantError && err != nil {
				t.Errorf("Validate() = %v, want nil", err)
			}
		})
	}
}
