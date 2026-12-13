package overview_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/overview"
)

// TC-010 — the purpose of a service and the sentence of each slice come from the package comment; a gap without
// (S-014, S-028).
func TestSentenceFromPackageComment(t *testing.T) {
	cases := []struct {
		name    string
		fixture string
		kind    overview.Kind
		part    func(page string) string // the place on the overview page the sentence belongs to
		want    string
		notWant string
	}{
		{"purpose from cmd/<service>", shopFixture, overview.Service, func(p string) string { return p }, "runs the shop.", "It listens on 8080"},
		{"sentence of slice orders", shopFixture, overview.Service, func(p string) string { return details(p, "orders") }, "lists orders.", "It also creates them"},
		{"slice notify without package comment", shopFixture, overview.Service, func(p string) string { return details(p, "notify") }, "Lücke: kein Paketkommentar", ""},
		{"cmd/gateway without package comment", gatewayFixture, overview.Gateway, func(p string) string { return p }, "Lücke: kein Paketkommentar", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the fixture with its package comments
			root := fixture(t, tc.fixture)

			// when
			generate(t, root, tc.kind)

			// then
			part := tc.part(read(t, root, readme))
			if !strings.Contains(part, tc.want) {
				t.Errorf("%q missing in:\n%s", tc.want, part)
			}
			if tc.notWant != "" && strings.Contains(part, tc.notWant) {
				t.Errorf("more than the first sentence: %q in:\n%s", tc.notWant, part)
			}
		})
	}
}

// TC-011 — diagram of the slices with their dependencies on database, broker and Go building blocks, one block per
// slice (S-015, S-016).
func TestSliceDiagramAndBlocks(t *testing.T) {
	// given: orders uses the database directly and the Go building block tokencheck, notify the broker, sessionlist the
	// database only through the shared package store
	root := fixture(t, shopFixture)

	// when
	generate(t, root, overview.Service)

	// then
	page := read(t, root, readme)
	got := namedEdges(charts(section(page, "Slices")))
	want := []string{"notify→Broker\t", "orders→Datenbank\t", "orders→tokencheck\t", "sessionlist→Datenbank\t"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("edges\n%q\nwant\n%q", got, want)
	}
	for slice, sentence := range map[string]string{"orders": "lists orders.", "notify": "Lücke: kein Paketkommentar",
		"sessionlist": "shows the open sessions."} {
		if !strings.Contains(details(page, slice), sentence) {
			t.Errorf("no block of %s with %q", slice, sentence)
		}
	}
}

// TC-012 — content of a slice block; "keine" for what a slice does not have (S-017, S-018, S-019, S-020).
func TestSliceBlockContent(t *testing.T) {
	// given: orders has two routes, sends an event, uses users directly and sessions through store, one data object;
	// notify has none of that; slice c sends c.sent.v1 only through the shared package outbox; slice d uses outbox, but
	// only a function that sends no event
	root := fixture(t, shopFixture)
	replaceIn(t, root, "schemas/schemas/event-registry.yaml", "events:\n",
		"events:\n  c.sent.v1:\n    publisher: shop\n    consumers: [other]\n")
	write(t, root, "internal/shared/outbox/outbox.go",
		"// Package outbox sends the events of several slices.\npackage outbox\n\n// SendC sends c.sent.v1.\nfunc SendC() string { return \"c.sent.v1\" }\n\n// Name is the name of the outbox.\nfunc Name() string { return \"outbox\" }\n")
	write(t, root, "internal/features/c/c.go",
		"// Package c sends through the outbox.\npackage c\n\nimport \"shop/internal/shared/outbox\"\n\n// Send sends.\nfunc Send() { _ = outbox.SendC() }\n")
	write(t, root, "internal/features/d/d.go",
		"// Package d names the outbox.\npackage d\n\nimport \"shop/internal/shared/outbox\"\n\n// Name names the outbox.\nfunc Name() string { return outbox.Name() }\n")

	// when
	generate(t, root, overview.Service)

	// then
	page := read(t, root, readme)
	orders, notify, sliceC, sliceD := details(page, "orders"), details(page, "notify"), details(page, "c"), details(page, "d")
	checks := []struct {
		what string
		ok   bool
	}{
		{"route GET /orders for every role", len(linesWith(orders, "GET", "/orders", "admin, user, guest")) == 1},
		{"route POST /orders only for admin", len(linesWith(orders, "POST", "/orders", "admin")) == 1 &&
			len(linesWith(orders, "POST", "/orders", "user")) == 0},
		{"event a.created.v1", strings.Contains(orders, "a.created.v1")},
		{"tables users and sessions as an approximation", strings.Contains(orders, "users") &&
			strings.Contains(orders, "sessions") && strings.Contains(orders, "Näherung")},
		{"data object Order as table field/type", regexp.MustCompile(`\|\s*Feld\s*\|\s*Typ\s*\|`).MatchString(orders) &&
			regexp.MustCompile(`\|\s*Customer\s*\|\s*string\s*\|`).MatchString(orders) &&
			regexp.MustCompile(`\|\s*Total\s*\|\s*int\s*\|`).MatchString(orders)},
		{"c: c.sent.v1 as sent", len(linesWith(sliceC, "Events", "c.sent.v1", "gesendet")) == 1},
		{"d: Events keine", len(linesWith(sliceD, "Events", "keine")) == 1},
	}
	for _, label := range []string{"Wege", "Events", "Tabellen", "Datenobjekte"} {
		checks = append(checks, struct {
			what string
			ok   bool
		}{"notify: " + label + " keine", len(linesWith(notify, label, "keine")) == 1})
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s: not in block\n%s\n---\n%s\n---\n%s\n---\n%s", c.what, orders, notify, sliceC, sliceD)
		}
	}
}

// TC-013 — only structs marked with `// overview:data` are data objects (S-021).
func TestOnlyMarkedStructsAreDataObjects(t *testing.T) {
	cases := []struct {
		name, source, typeName, field string
		dataObject                    bool
	}{
		{"only the marker above", "// overview:data\ntype Invoice struct {\n\tInvoiceAmount int\n}\n", "Invoice", "InvoiceAmount", true},
		{"doc comment, then the marker", "// Receipt is a receipt.\n// overview:data\ntype Receipt struct {\n\tReceiptNumber string\n}\n", "Receipt", "ReceiptNumber", true},
		{"without marker", "// Coupon is a coupon.\ntype Coupon struct {\n\tCouponCode string\n}\n", "Coupon", "CouponCode", false},
		{"marker, blank line, struct", "// overview:data\n\ntype Voucher struct {\n\tVoucherValue int\n}\n", "Voucher", "VoucherValue", false},
		{"marker above a function", "// overview:data\nfunc Refund(refundAmount int) int { return refundAmount }\n", "Refund", "refundAmount", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: slice orders with the declaration of the case
			root := fixture(t, shopFixture)
			write(t, root, "internal/features/orders/marked.go", "package orders\n\n"+tc.source)

			// when
			generate(t, root, overview.Service)

			// then
			all := strings.Join(mapValues(snapshot(t, root)), "\n")
			orders := details(read(t, root, readme), "orders")
			if tc.dataObject && (!strings.Contains(orders, tc.typeName) || !strings.Contains(orders, tc.field)) {
				t.Errorf("%s with %s not a data object of orders:\n%s", tc.typeName, tc.field, orders)
			}
			if !tc.dataObject && (strings.Contains(all, tc.typeName) || strings.Contains(all, tc.field)) {
				t.Errorf("%s appears in the overview", tc.typeName)
			}
		})
	}
}

// TC-016 — a route without contract is a gap; the route of the Go building block (/healthz) is not listed; roles from a
// package-level variable are read, roles that cannot be read are a gap, never „öffentlich“ (S-023).
func TestRouteWithoutContractAndBuildingBlockRoute(t *testing.T) {
	// given: a route GET /orders/export the contract does not describe; /healthz comes from the Go building block
	root := fixture(t, shopFixture)
	replaceIn(t, root, "internal/app/app.go", "\t\t{Pattern: \"GET /sessions\"",
		"\t\t{Pattern: \"GET /orders/export\", Roles: tokencheck.AllRoles, Handler: orders.List(pool)},\n\t\t{Pattern: \"GET /sessions\"")
	// given: a route whose roles name a package-level variable, and one whose roles come from a function call
	replaceIn(t, root, "internal/app/app.go", "\t\t{Pattern: \"GET /sessions\"",
		"\t\t{Pattern: \"GET /orders/archive\", Roles: archiveRoles, Handler: orders.List(pool)},\n"+
			"\t\t{Pattern: \"GET /orders/stats\", Roles: statsRoles(), Handler: orders.List(pool)},\n\t\t{Pattern: \"GET /sessions\"")
	replaceIn(t, root, "internal/app/app.go", "// Run starts the shop.",
		"var archiveRoles = []tokencheck.Role{tokencheck.RoleAdmin}\n\n"+
			"func statsRoles() []tokencheck.Role { return tokencheck.AllRoles }\n\n// Run starts the shop.")

	// when
	generate(t, root, overview.Service)

	// then
	routes := section(read(t, root, readme), "Wege")
	if len(linesWith(routes, "/orders/export", "Lücke: nicht im Vertrag")) != 1 {
		t.Errorf("no gap for /orders/export in:\n%s", routes)
	}
	if strings.Contains(routes, "/healthz") {
		t.Errorf("/healthz listed:\n%s", routes)
	}
	if len(linesWith(routes, "/orders/archive", "| admin |")) != 1 {
		t.Errorf("/orders/archive not with the roles of its package-level variable (admin):\n%s", routes)
	}
	if len(linesWith(routes, "/orders/stats", "Lücke: Rollen nicht lesbar")) != 1 || len(linesWith(routes, "/orders/stats", "öffentlich")) != 0 {
		t.Errorf("/orders/stats not with the gap „Lücke: Rollen nicht lesbar“ (and never „öffentlich“):\n%s", routes)
	}
}

// TC-018 — events with their fields from the schema of the contract; a gap without schema (S-026).
func TestEventsWithFieldsFromTheSchema(t *testing.T) {
	// given: the registry — shop sends a.created.v1 (schema with id, name) and receives b.deleted.v1 (no schema)
	root := fixture(t, shopFixture)

	// when
	generate(t, root, overview.Service)

	// then
	events := section(read(t, root, readme), "Events")
	sent, received := eventPart(events, "a.created.v1"), eventPart(events, "b.deleted.v1")
	if !strings.Contains(sent.heading, "gesendet") ||
		!regexp.MustCompile(`\|\s*id\s*\|[^|\n]*string`).MatchString(sent.body) ||
		!regexp.MustCompile(`\|\s*name\s*\|[^|\n]*string`).MatchString(sent.body) {
		t.Errorf("a.created.v1 not as sent with id and name and their types:\n%s", events)
	}
	if !strings.Contains(received.heading, "empfangen") || !strings.Contains(received.body, "Lücke: kein Schema") {
		t.Errorf("b.deleted.v1 not as received with a gap:\n%s", events)
	}
}

// eventPart is the subsection (### heading) of an event in the section Events.
func eventPart(events, name string) struct{ heading, body string } {
	for _, chunk := range strings.Split(events, "\n### ")[1:] {
		heading, body, _ := strings.Cut(chunk, "\n")
		if strings.Contains(heading, name) {
			return struct{ heading, body string }{heading, body}
		}
	}
	return struct{ heading, body string }{}
}

// TC-019 — the tests with a test reference and where they are (S-027).
func TestTestsWithTestReference(t *testing.T) {
	cases := []struct {
		name   string
		files  map[string]string
		listed map[string]string // test reference → place (file:line, or file: for a reference inside the test)
		absent []string
		none   bool
	}{
		{"comment over a Go test", map[string]string{"tests/unit/x_test.go": "package unit\n\nimport \"testing\"\n\n// 010 TC-003 — x\nfunc TestX(t *testing.T) {}\n"},
			map[string]string{"010 TC-003": "tests/unit/x_test.go:6"}, nil, false},
		{"test names tc_010_004 and test_tc_010_005_leer", map[string]string{
			"tests/skripte/x.sh": "# shellcheck shell=bash\n\ntc_010_004() {\n    true\n}\n",
			"tests/py/test_x.py": "def test_tc_010_005_leer():\n    pass\n"},
			map[string]string{"010 TC-004": "tests/skripte/x.sh:3", "010 TC-005": "tests/py/test_x.py:1"}, nil, false},
		{"only TC-024", map[string]string{"tests/unit/y_test.go": "package unit\n\nimport \"testing\"\n\n// TC-024 — y\nfunc TestY(t *testing.T) {}\n"},
			nil, []string{"TC-024"}, false},
		{"under bausteine/", map[string]string{"bausteine/x_test.go": "package x\n\nimport \"testing\"\n\n// 010 TC-007 — x\nfunc TestX(t *testing.T) {}\n"},
			nil, []string{"TC-007"}, false},
		{"under testdata/", map[string]string{"internal/features/orders/testdata/a_test.go": "package a\n\nimport \"testing\"\n\n// 010 TC-008 — a\nfunc TestA(t *testing.T) {}\n"},
			nil, []string{"TC-008"}, false},
		{"subtest name t.Run(\"010 TC-009 leer\", …)", map[string]string{"tests/unit/z_test.go": "package unit\n\nimport \"testing\"\n\nfunc TestZ(t *testing.T) {\n\tt.Run(\"010 TC-009 leer\", func(t *testing.T) {})\n}\n"},
			map[string]string{"010 TC-009": "tests/unit/z_test.go:"}, nil, false},
		{"table field name: \"010 TC-009 …\"", map[string]string{"tests/unit/z_test.go": "package unit\n\nimport \"testing\"\n\nfunc TestZ(t *testing.T) {\n\tcases := []struct{ name string }{\n\t\t{name: \"010 TC-009 leer\"},\n\t}\n\tfor _, tc := range cases {\n\t\tt.Run(tc.name, func(t *testing.T) {})\n\t}\n}\n"},
			map[string]string{"010 TC-009": "tests/unit/z_test.go:"}, nil, false},
		{"comment // 010 TC-010 in the body of func TestY", map[string]string{"tests/unit/y_test.go": "package unit\n\nimport \"testing\"\n\nfunc TestY(t *testing.T) {\n\t// 010 TC-010\n\t_ = t\n}\n"},
			map[string]string{"010 TC-010": "tests/unit/y_test.go:"}, nil, false},
		{"func TestZ(t *testing.T) { t.Run(\"010 TC-011 …\", …) } in one line", map[string]string{"tests/unit/z_test.go": "package unit\n\nimport \"testing\"\n\nfunc TestZ(t *testing.T) { t.Run(\"010 TC-011 eine Zeile\", nil) }\n"},
			map[string]string{"010 TC-011": "tests/unit/z_test.go:"}, nil, false},
		{"t.Run(\"010 TC-012 …\", …) after a raw string with lines in column 0", map[string]string{"tests/unit/z_test.go": "package unit\n\nimport \"testing\"\n\nfunc TestZ(t *testing.T) {\n\ts := `\nSpalte 0\n`\n\t_ = s\n\tt.Run(\"010 TC-012 nach dem Raw-String\", func(t *testing.T) {})\n}\n"},
			map[string]string{"010 TC-012": "tests/unit/z_test.go:"}, nil, false},
		{"Bash test tc_x() { with a body echo \"010 TC-013 …\" not indented", map[string]string{"tests/skripte/x.sh": "# shellcheck shell=bash\n\ntc_x() {\necho \"010 TC-013 ohne Einrückung\"\n}\n"},
			map[string]string{"010 TC-013": "tests/skripte/x.sh:"}, nil, false},
		{"no test with a test reference", nil, nil, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the fixture service with the test files of the case
			root := fixture(t, shopFixture)
			for rel, content := range tc.files {
				write(t, root, rel, content)
			}

			// when
			generate(t, root, overview.Service)

			// then
			tests := section(read(t, root, readme), "Tests")
			for ref, place := range tc.listed {
				if len(linesWith(tests, ref, place)) != 1 {
					t.Errorf("%s at %s not listed:\n%s", ref, place, tests)
				}
			}
			for _, ref := range tc.absent {
				if strings.Contains(tests, ref) {
					t.Errorf("%s listed:\n%s", ref, tests)
				}
			}
			if tc.none && !strings.Contains(tests, "keine") {
				t.Errorf("no \"keine\":\n%s", tests)
			}
		})
	}
}

// TC-030 — no coverage value in the overview; it names .cover/ as the place of the report (S-048, S-049).
func TestNoCoverageValueInTheOverview(t *testing.T) {
	// given: coverage raw data of 87.3 %
	root := fixture(t, shopFixture)
	write(t, root, ".cover/service.out", "mode: set\n"+
		"shop/internal/features/orders/orders.go:1.1,2.2 873 1\n"+
		"shop/internal/features/orders/orders.go:3.1,4.2 127 0\n")

	// when
	generate(t, root, overview.Service)

	// then
	for path, content := range snapshot(t, root) {
		if strings.Contains(content, "87.3") || strings.Contains(content, "87,3") {
			t.Errorf("%s names the coverage value", path)
		}
	}
	if !strings.Contains(read(t, root, readme), ".cover/") {
		t.Error("the overview does not name .cover/")
	}
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}
