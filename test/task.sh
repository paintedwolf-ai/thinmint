#!/bin/sh
# Exercise the public entry point with disposable tools, including a refusing scheduler.
set -eu
d=$(mktemp -d "${TMPDIR:-/tmp}/thinmint-task.XXXXXXXX")
trap 'rm -rf "$d"' EXIT
cp ./task "$d/task"
cd "$d"
export PATH="$PWD:$PATH"
cat >go <<'GO'
#!/bin/sh
set -eu
test -f ./task
case $1 in
    test)
        if [ "$2" = -race ]; then
            test "$CGO_ENABLED" = 1
            test "$3" = -count=1; test "$4" = -timeout=16m
        else
            test "$CGO_ENABLED" = 0
            test "$2" = -count=1
        fi ;;
    build|vet) test "$CGO_ENABLED" = 0 ;;
    *) exit 1 ;;
esac
if [ -n "${SELECT-}" ]; then
    test "$#" = 5
    test "$3" = ./pkg
    test "$4" = -run
    test "$5" = "$SELECT"
fi
touch "ran-$1-$CGO_ENABLED"
exit "${GO_EXIT:-0}"
GO
cat >gofmt <<'FMT'
#!/bin/sh
set -eu
test "$1" = -l
test "$2" = .
touch checked
if [ -e dirty ]; then echo example.go; fi
FMT
cat >'queue tool' <<'HOOK'
#!/bin/sh
set -eu
case $1 in
    run)
        test "$2" = --
        shift 2
        if [ -e paused ]; then exit 37; fi
        exec "$@" ;;
    status) test "$#" = 1; touch status ;;
    cancel)
        test "$#" = 4
        test "$2" = ab12
        test "$3" = --reason
        test "$4" = "confirmed stall"
        touch cancelled ;;
    *) exit 1 ;;
esac
HOOK
chmod +x go gofmt 'queue tool'

expect() {
    want=$1
    shift
    rc=0
    ./task "$@" || rc=$?
    [ "$rc" = "$want" ] || { echo "$*: expected $want, got $rc" >&2; exit 1; }
}

unset THINMINT_ADMISSION
expect 2 test:status
touch dirty
expect 1 verify
test ! -e ran-vet-0
rm dirty
mkdir nested
(cd nested && ../task verify)
for result in checked ran-vet-0 ran-build-0 ran-test-0 ran-test-1; do
    test -f "$result"
    rm "$result"
done

export THINMINT_ADMISSION=
expect 2 test
export THINMINT_ADMISSION='./queue tool'
expect 2 test
export THINMINT_ADMISSION="$PWD/queue tool"
touch paused
expect 37 verify
expect 37 test
test ! -e checked
test ! -e ran-test-0
rm paused
expect 2 test --
expect 0 test:status
expect 2 test:cancel -- ab12
test ! -e cancelled
expect 0 test:cancel -- ab12 --reason 'confirmed stall'
test -e status; test -e cancelled
export GO_EXIT=19 SELECT='^TestCases$/spaces and [a-z]*$'
expect 19 test -- ./pkg -run "$SELECT"
test -e ran-test-0
