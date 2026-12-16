package cli

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Askrike/ent/internal/api"
)

func TestAdminUserShowsQuotaAndExtensionPanels(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	u := api.AdminUserDetail{AdminUser: api.AdminUser{User: api.User{Login: "octocat", CreatedAt: time.Now(), Quota: api.Quota{CPUs: 4, MemoryMB: 8192, DiskGB: 100}, Usage: api.Usage{CPUs: 2, MemoryMB: 4096, DiskGB: 30}}}}
	printAdminUser(u, []api.AdminPanel{{Title: "Billing", Rows: []api.AdminPanelRow{{Label: "Plan", Value: "$100.00 a month"}}, Link: &api.Link{Label: "Open in billing", Href: "https://billing.example/admin/customers/u1"}}})
	w.Close()
	os.Stdout = stdout
	out, _ := io.ReadAll(r)
	for _, want := range []string{"quota: 2/4 vCPU, 4/8G memory, 30/100G disk", "Billing", "Plan", "$100.00 a month", "Open in billing: https://billing.example/admin/customers/u1"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestAdminUserShowsTheSummaryOfExtensionPages(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	u := api.AdminUserDetail{AdminUser: api.AdminUser{User: api.User{Login: "octocat", CreatedAt: time.Now()}}}
	page := api.Page{Title: "Billing", Sections: []api.PageSection{
		{Title: "Billing", Note: "Payment failed", Stats: []api.PageStat{{Label: "Plan", Value: "$20 / month"}, {Label: "Can run now", Value: "No", Note: "told: Your last payment failed."}}, Table: &api.PageTable{Columns: []api.PageColumn{{Label: "SolvaPay"}, {Label: ""}}, Rows: []api.PageTableRow{{Cells: []string{"Customer", "cus_5"}}}}},
		{Title: "Grant credit", Fields: []api.PageField{{Name: "amount", Label: "Amount"}}},
	}}
	printAdminUser(u, nil, func() { printUserPages([]api.Page{page}, "https://ent.example/users/u1") })
	w.Close()
	os.Stdout = stdout
	out, _ := io.ReadAll(r)
	for _, want := range []string{"Billing  Payment failed", "$20 / month", "No (told: Your last payment failed.)", "cus_5", "More, and the buttons, on https://ent.example/users/u1"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(string(out), "Grant credit") {
		t.Errorf("printed more than the summary:\n%s", out)
	}
}
