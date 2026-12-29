package core

import "testing"

func TestTSTypeofImportAllowsT410AndT411(t *testing.T) {
	res := scanAllowFile(t, "mock.test.ts", `import { expect, test, vi } from "vitest";

test("with_t411", async () => {
  const actual = await vi.importActual<typeof import("./api")>("./api");
  expect(actual);
});

test("with_t410", async () => {
  const actual = await vi.importActual<typeof import("./api")>("./api");
  try {
    actual.run();
  } catch (e: any) {
    expect(e.message).toContain("bad");
  }
});
`)
	if res.Unread != nil {
		t.Fatalf("unexpected unread/parse loss: %+v", res.Unread)
	}
	var gotT411, gotT410 int
	for _, f := range res.Findings {
		switch f.RuleID {
		case "T411":
			gotT411++
		case "T410":
			gotT410++
		}
	}
	if gotT411 != 1 || gotT410 != 1 {
		t.Fatalf("expected 1 T411 and 1 T410, got T411=%d T410=%d (findings=%+v)", gotT411, gotT410, res.Findings)
	}

	// Multi-line typeof import(...) must preserve line breaks so line numbers and allow comments match.
	ml := scanAllowFile(t, "multiline.test.ts", `import { expect, test, vi } from "vitest";

test("multiline_open", async () => {
  const actual = await vi.importActual<
    typeof import(
      "./api"
    )
  >("./api");
  expect(actual);
});

test("multiline_allowed", async () => {
  const actual = await vi.importActual<
    typeof import(
      "./api"
    )
  >("./api");
  // thinmint: allow T411 intentional
  expect(actual);
});
`)
	if ml.Unread != nil {
		t.Fatalf("unexpected unread/parse loss: %+v", ml.Unread)
	}
	if len(ml.Findings) != 2 {
		t.Fatalf("expected 2 findings, got %+v", ml.Findings)
	}
	if ml.Findings[0].Line != 9 || ml.Findings[0].Status != "" {
		t.Errorf("multiline_open finding = line %d status %q, want line 9 status empty", ml.Findings[0].Line, ml.Findings[0].Status)
	}
	if ml.Findings[1].Line != 19 || ml.Findings[1].Status != "allowed" {
		t.Errorf("multiline_allowed finding = line %d status %q, want line 19 status allowed", ml.Findings[1].Line, ml.Findings[1].Status)
	}
}
