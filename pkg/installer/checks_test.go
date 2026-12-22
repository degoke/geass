package installer

import (
	"strings"
	"testing"
)

// MemTotal on machines sold as 4 GB, as the kernel reports it in kB.
func TestAServerSoldAsFourGigabytesPassesTheMemoryCheck(t *testing.T) {
	for name, memKB := range map[string]int{
		"a full 4 GiB":                   4194304,
		"a typical 4 GiB cloud VM":       4024000,
		"a 4 GiB VM with a crash kernel": 3645000,
		"4 GB in decimal, less overhead": 3788800,
		"the least that passes":          3400 * 1024,
	} {
		if err := checkMemory(memKB); err != nil {
			t.Errorf("%s (%d kB) was refused: %v", name, memKB, err)
		}
	}
}

func TestAServerWithTooLittleMemoryIsRefusedWithTheFigures(t *testing.T) {
	err := checkMemory(1951684) // what a 2 GiB EC2 t3.small reports
	if err == nil {
		t.Fatal("a 2 GiB machine must not pass")
	}
	for _, want := range []string{"1905 MB", "3400", "4 GB"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err, want)
		}
	}
	if checkMemory(minMemoryMiB*1024-1) == nil || checkMemory(minMemoryMiB*1024) != nil {
		t.Error("the threshold is exactly minMemoryMiB")
	}
}
