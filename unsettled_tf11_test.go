package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestTF11UnsettledChecks(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name: "ts unawaited resolves reports T629",
			files: map[string]string{
				"u.test.ts": "test('unawaited', async () => {\n  expect(load(1)).resolves.toEqual({ id: 1 });\n});\n",
			},
			want: true,
		},
		{
			name: "ts awaited resolves clears T629",
			files: map[string]string{
				"u.test.ts": "test('awaited', async () => {\n  await expect(load(1)).resolves.toEqual({ id: 1 });\n});\n",
			},
			want: false,
		},
		{
			name: "ts returned resolves clears T629",
			files: map[string]string{
				"u.test.ts": "test('returned', () => {\n  return expect(load(1)).resolves.toEqual({ id: 1 });\n});\n",
			},
			want: false,
		},
		{
			name: "ts unreturned .then callback on async function reports T629",
			files: map[string]string{
				"u.test.ts": "async function load(id: number) { return { id }; }\ntest('then', () => {\n  load(1).then(cart => { expect(cart.id).toBe(2); });\n});\n",
			},
			want: true,
		},
		{
			name: "ts unreturned .then callback on Promise.resolve reports T629",
			files: map[string]string{
				"u.test.ts": "test('promise resolve', () => {\n  Promise.resolve(1).then(x => { expect(x).toBe(2); });\n});\n",
			},
			want: true,
		},
		{
			name: "ts synchronous custom thenable does not report T629",
			files: map[string]string{
				"u.test.ts": "test('sync thenable', () => {\n  const obj = { then(cb: (v: number) => void) { cb(2); } };\n  obj.then(x => { expect(x).toBe(2); });\n});\n",
			},
			want: false,
		},
		{
			name: "ts unresolved helper .then does not report T629",
			files: map[string]string{
				"u.test.ts": "test('unresolved then', () => {\n  unknownHelper(1).then(x => { expect(x).toBe(2); });\n});\n",
			},
			want: false,
		},
		{
			name: "ts returned .then callback clears T629",
			files: map[string]string{
				"u.test.ts": "async function load(id: number) { return { id }; }\ntest('ret then', () => {\n  return load(1).then(cart => { expect(cart.id).toBe(2); });\n});\n",
			},
			want: false,
		},
		{
			name: "ts .then callback with done param clears T629",
			files: map[string]string{
				"u.test.ts": "async function load(id: number) { return { id }; }\ntest('done', (done) => {\n  load(1).then(cart => { expect(cart.id).toBe(2); done(); });\n});\n",
			},
			want: false,
		},
		{
			name: "go unjoined goroutine check reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGo(t *testing.T) {\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n}\n",
			},
			want: true,
		},
		{
			name: "go goroutine followed by matching wg.Wait() clears T629",
			files: map[string]string{
				"u_test.go": "package p\nimport (\"sync\"; \"testing\")\nfunc TestGoWait(t *testing.T) {\n\tvar wg sync.WaitGroup\n\twg.Add(1)\n\tgo func() {\n\t\tdefer wg.Done()\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n\twg.Wait()\n}\n",
			},
			want: false,
		},
		{
			name: "go goroutine followed by unrelated WaitGroup.Wait() still reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport (\"sync\"; \"testing\")\nfunc TestGoWrongWG(t *testing.T) {\n\tvar wg1, wg2 sync.WaitGroup\n\twg1.Add(1)\n\tgo func() {\n\t\tdefer wg1.Done()\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n\twg2.Wait()\n}\n",
			},
			want: true,
		},
		{
			name: "go goroutine followed by custom Wait() still reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\ntype customWG struct{}\nfunc (c *customWG) Done() {}\nfunc (c *customWG) Wait() {}\nfunc TestGoCustomWait(t *testing.T) {\n\tvar wg customWG\n\tgo func() {\n\t\tdefer wg.Done()\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n\twg.Wait()\n}\n",
			},
			want: true,
		},
		{
			name: "go two goroutines with only one joined still reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport (\"sync\"; \"testing\")\nfunc TestGoTwoOneJoined(t *testing.T) {\n\tvar wg sync.WaitGroup\n\twg.Add(1)\n\tgo func() {\n\t\tdefer wg.Done()\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad1\")\n\t\t}\n\t}()\n\tgo func() {\n\t\tif work() != 2 {\n\t\t\tt.Errorf(\"bad2\")\n\t\t}\n\t}()\n\twg.Wait()\n}\n",
			},
			want: true,
		},
		{
			name: "go goroutine followed by matching channel receive clears T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoChan(t *testing.T) {\n\tdone := make(chan struct{})\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tclose(done)\n\t}()\n\t<-done\n}\n",
			},
			want: false,
		},
		{
			name: "go goroutine followed by matched send and assigned channel receive clears T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoChanSend(t *testing.T) {\n\tdone := make(chan bool, 1)\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tdone <- true\n\t}()\n\t_ = <-done\n}\n",
			},
			want: false,
		},
		{
			name: "go goroutine followed by unrelated channel receive still reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoWrongChan(t *testing.T) {\n\tdone := make(chan struct{})\n\tother := make(chan struct{})\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tclose(done)\n\t}()\n\t<-other\n}\n",
			},
			want: true,
		},
		{
			name: "go send before check still reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoSendBeforeCheck(t *testing.T) {\n\tdone := make(chan bool, 1)\n\tgo func() {\n\t\tdone <- true\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n\t<-done\n}\n",
			},
			want: true,
		},
		{
			name: "go early wg.Done before check still reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport (\"sync\"; \"testing\")\nfunc TestGoEarlyDone(t *testing.T) {\n\tvar wg sync.WaitGroup\n\twg.Add(1)\n\tgo func() {\n\t\twg.Done()\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n\twg.Wait()\n}\n",
			},
			want: true,
		},
		{
			name: "go two producers sharing one channel with single receive still reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoSharedChan(t *testing.T) {\n\tdone := make(chan bool, 2)\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"a\")\n\t\t}\n\t\tdone <- true\n\t}()\n\tgo func() {\n\t\tif work() != 2 {\n\t\t\tt.Errorf(\"b\")\n\t\t}\n\t\tdone <- true\n\t}()\n\t<-done\n}\n",
			},
			want: true,
		},
		{
			name: "go block-local shadowed channel does not settle outer goroutine",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoBlockShadowChan(t *testing.T) {\n\tdone := make(chan struct{})\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tclose(done)\n\t}()\n\t{\n\t\tdone := make(chan struct{})\n\t\t<-done\n\t}\n}\n",
			},
			want: true,
		},
		{
			name: "go preloaded buffered channel does not settle goroutine",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoPreloadedChan(t *testing.T) {\n\tdone := make(chan struct{}, 1)\n\tdone <- struct{}{}\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tdone <- struct{}{}\n\t}()\n\t<-done\n}\n",
			},
			want: true,
		},
		{
			name: "go checkless sender goroutine competes with checked goroutine on shared channel",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoChecklessSender(t *testing.T) {\n\tdone := make(chan struct{}, 2)\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tdone <- struct{}{}\n\t}()\n\tgo func() {\n\t\tdone <- struct{}{}\n\t}()\n\t<-done\n}\n",
			},
			want: true,
		},
		{
			name: "go aliased channel real join abstains on T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoAliasedJoin(t *testing.T) {\n\tch := make(chan int)\n\talias := ch\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tch <- 1\n\t}()\n\t<-alias\n}\n",
			},
			want: false,
		},
		{
			name: "go aliased channel preloaded via alias abstains on T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoAliasedChan(t *testing.T) {\n\tch := make(chan int, 1)\n\talias := ch\n\talias <- 1\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tch <- 2\n\t}()\n\t<-ch\n}\n",
			},
			want: false,
		},
		{
			name: "go escaped WaitGroup pointer wait abstains on T629",
			files: map[string]string{
				"u_test.go": "package p\nimport (\"sync\"; \"testing\")\nfunc TestGoEscapedWG(t *testing.T) {\n\tvar wg sync.WaitGroup\n\tp := &wg\n\twg.Add(1)\n\tgo func() {\n\t\tdefer wg.Done()\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n\tp.Wait()\n}\n",
			},
			want: false,
		},
		{
			name: "go non-literal WaitGroup Add abstains on T629",
			files: map[string]string{
				"u_test.go": "package p\nimport (\"sync\"; \"testing\")\nfunc TestGoConstAddWG(t *testing.T) {\n\tconst n = 1\n\tvar wg sync.WaitGroup\n\twg.Add(n)\n\tgo func() {\n\t\tdefer wg.Done()\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n\twg.Wait()\n}\n",
			},
			want: false,
		},
		{
			name: "ts earlier sync thenable is not detached by later Promise.resolve rebind",
			files: map[string]string{
				"u.test.ts": "test('sync then rebind', () => {\n  let p: any = { then(cb: (v: number) => void) { cb(1); } };\n  p.then((x: number) => { expect(x).toBe(1); });\n  p = Promise.resolve(2);\n});\n",
			},
			want: false,
		},
		{
			name: "ts reassigned top-level let async binding does not report T629",
			files: map[string]string{
				"u.test.ts": "let load: any = async () => 1;\nload = () => ({ then(cb: (v: number) => void) { cb(1); } });\ntest('sync', () => {\n  load().then((x: number) => { expect(x).toBe(1); });\n});\n",
			},
			want: false,
		},
		{
			name: "ts stable top-level const async binding reports T629",
			files: map[string]string{
				"u.test.ts": "const load = async () => 1;\ntest('async const', () => {\n  load().then((x: number) => { expect(x).toBe(1); });\n});\n",
			},
			want: true,
		},
		{
			name: "ts reassigned top-level async function declaration does not report T629",
			files: map[string]string{
				"u.test.js": "async function load() { return 1; }\nload = () => ({ then(cb) { cb(1); } });\ntest('sync fn', () => {\n  load().then(x => { expect(x).toBe(1); });\n});\n",
			},
			want: false,
		},
		{
			name: "go joined WaitGroup with inline comments clears T629",
			files: map[string]string{
				"u_test.go": "package p\nimport (\"sync\"; \"testing\")\nfunc TestGoWaitComments(t *testing.T) {\n\tvar wg sync.WaitGroup\n\twg.Add(/* one */ 1)\n\tgo func() {\n\t\t// signal on exit\n\t\tdefer wg.Done(/* done */)\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n\twg.Wait(/* joined */)\n}\n",
			},
			want: false,
		},
		{
			name: "go detached WaitGroup with inline comments still reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport (\"sync\"; \"testing\")\nfunc TestGoUnrelatedWaitComments(t *testing.T) {\n\tvar wg1, wg2 sync.WaitGroup\n\twg1.Add(/* one */ 1)\n\tgo func() {\n\t\tdefer wg1.Done(/* done */)\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n\twg2.Wait(/* unrelated */)\n}\n",
			},
			want: true,
		},
		{
			name: "go joined close channel with inline comments clears T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoCloseComments(t *testing.T) {\n\tdone := make(chan struct{})\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tclose(/* signal */ done)\n\t}()\n\t<-done\n}\n",
			},
			want: false,
		},
		{
			name: "go detached close channel with inline comments still reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoWrongCloseComments(t *testing.T) {\n\tdone := make(chan struct{})\n\tother := make(chan struct{})\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tclose(/* signal */ done)\n\t}()\n\t<-other\n}\n",
			},
			want: true,
		},
		{
			name: "ts stable const async with inline comments reports T629",
			files: map[string]string{
				"u.test.ts": "/* helper */\nconst /* async */ load = async () => 1;\ntest('async comment', () => {\n  load(/* arg */).then(/* cb */ (x: number) => { expect(x).toBe(1); });\n});\n",
			},
			want: true,
		},
		{
			name: "ts sync thenable with inline comments does not report T629",
			files: map[string]string{
				"u.test.ts": "test('sync comment', () => {\n  const obj = { then(cb: (v: number) => void) { cb(1); } };\n  obj.then(/* cb */ (x: number) => { expect(x).toBe(1); });\n});\n",
			},
			want: false,
		},
	}

	probePath := filepath.Join(t.TempDir(), "unsettled-probe.yaml")
	if err := os.WriteFile(probePath, []byte(`schema: thinmint.rules/v1
rules:
- id: XUnsettled
  title: Unsettled check probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      all:
      - call: [check.reachable, test, item]
      - exists:
          from: item.regions
          as: region
          where:
            all:
            - fact: [region_kind, region, detached]
            - not:
                fact: [settled, region]
  witness: source_span
  risk: Probe
  advice: Probe
`), 0o644); err != nil {
		t.Fatal(err)
	}
	probe, err := compile(probePath, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scanRevisions(t, tc.files, tc.files)
			r, err := engine.Scan(probe, engine.Options{Severity: "low"})
			if err != nil {
				t.Fatal(err)
			}
			if got := hasRule(r, "XUnsettled"); got != tc.want {
				t.Fatalf("hasRule(XUnsettled) = %v, want %v (groups=%d, warnings=%v)", got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}
