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
}
