package fiobinary

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"fmt"
	"testing"
)

func TestBinaryMatchesVerifiedStaticArtifact(t *testing.T) {
	for _, tc := range []struct {
		arch    string
		machine elf.Machine
	}{
		{"amd64", elf.EM_X86_64}, {"arm64", elf.EM_AARCH64},
	} {
		t.Run(tc.arch, func(t *testing.T) {
			data, digest, err := Binary(tc.arch)
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != digest {
				t.Fatalf("hash = %s, want %s", got, digest)
			}
			f, err := elf.NewFile(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if f.Machine != tc.machine {
				t.Fatalf("machine = %v", f.Machine)
			}
			for _, p := range f.Progs {
				if p.Type == elf.PT_INTERP {
					t.Fatal("binary requires a dynamic loader")
				}
			}
			libs, err := f.ImportedLibraries()
			if err != nil || len(libs) != 0 {
				t.Fatalf("dynamic dependencies = %v, %v", libs, err)
			}
		})
	}
}

func TestBinaryRejectsUnsupportedArchitecture(t *testing.T) {
	for _, arch := range []string{"", "ppc64le", "../fio-amd64"} {
		if _, _, err := Binary(arch); err == nil {
			t.Fatalf("accepted %q", arch)
		}
	}
}
