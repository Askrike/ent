package api

import (
	"strings"
	"testing"
)

func TestParseSizesReadsNamesAndShapesInOrder(t *testing.T) {
	sizes, err := ParseSizes(" small=2/4/51, medium=4/8/51,large=8/16/111,xlarge=16/32/251 ")
	if err != nil {
		t.Fatal(err)
	}
	want := SizeList{
		{Name: "small", CPUs: 2, MemoryMB: 4096, DiskGB: 51},
		{Name: "medium", CPUs: 4, MemoryMB: 8192, DiskGB: 51},
		{Name: "large", CPUs: 8, MemoryMB: 16384, DiskGB: 111},
		{Name: "xlarge", CPUs: 16, MemoryMB: 32768, DiskGB: 251},
	}
	if len(sizes) != len(want) {
		t.Fatalf("sizes %+v", sizes)
	}
	for i := range want {
		if sizes[i] != want[i] {
			t.Fatalf("size %d: %+v, want %+v", i, sizes[i], want[i])
		}
	}
	if got := sizes.Choices(); got != "small, medium, large or xlarge" {
		t.Fatalf("choices %q", got)
	}
	if xl, ok := sizes.ByName("xlarge"); !ok || xl.CPUs != 16 {
		t.Fatalf("xlarge %+v %v", xl, ok)
	}
}

func TestParseSizesRefusesMistakes(t *testing.T) {
	for spec, want := range map[string]string{
		"":                          "no sizes",
		"small":                     "name=vCPUs",
		"small=2/4":                 "name=vCPUs",
		"small=2/4/0":               "positive",
		"small=2/x/30":              "positive",
		"Small=2/4/30":              "lowercase",
		"custom=2/4/30":             "lowercase",
		"small=2/4/30,small=1/2/20": "twice",
	} {
		_, err := ParseSizes(spec)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want an error about %q", spec, err, want)
		}
	}
}

func TestBuiltInSizesAreUnchanged(t *testing.T) {
	if SizeChoices() != "small, medium or large" {
		t.Fatalf("choices %q", SizeChoices())
	}
	if m, ok := SizeByName("medium"); !ok || m.CPUs != 4 || m.MemoryMB != 8192 || m.DiskGB != 50 {
		t.Fatalf("medium %+v", m)
	}
	if one := (SizeList{{Name: "only"}}).Choices(); one != "only" {
		t.Fatalf("one size %q", one)
	}
}
