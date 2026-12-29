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
            test "$3" = -count=1
            test "$4" = -timeout=16m
            if [ -n "${SELECT-}" ]; then
                test "$#" = 7
                test "$5" = ./pkg
                test "$6" = -run
                test "$7" = "$SELECT"
            else
                test "$#" = 5
                test "$5" = ./...
            fi
        else
            test "$CGO_ENABLED" = 0
            test "$2" = -count=1
            if [ -n "${SELECT-}" ]; then
                test "$#" = 5
                test "$3" = ./pkg
                test "$4" = -run
                test "$5" = "$SELECT"
            else
                test "$#" = 3
                test "$3" = ./...
            fi
        fi ;;
    build|vet)
        test "$CGO_ENABLED" = 0
        test "$#" = 2
        test "$2" = ./... ;;
    *) exit 1 ;;
esac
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
        step=unknown
        case "$1:${2-}:${3-}" in
            sh:*) step=fmt:check ;;
            go:vet:*) step=vet ;;
            go:build:*) step=build ;;
            go:test:-race) step=test:race ;;
            go:test:*) step=test ;;
        esac
        if [ -e paused ] || [ "${REFUSE_STEP-}" = "$step" ]; then exit 37; fi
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

reset_state() {
    rm -f checked ran-vet-0 ran-build-0 ran-test-0 ran-test-1 status cancelled dirty paused
}

marker_for() {
    case $1 in
        fmt:check) echo checked ;;
        vet) echo ran-vet-0 ;;
        build) echo ran-build-0 ;;
        test) echo ran-test-0 ;;
        test:race) echo ran-test-1 ;;
        *) exit 1 ;;
    esac
}

unset THINMINT_ADMISSION
reset_state
expect 2 test:status

reset_state
touch dirty
expect 1 verify
test -f checked
test ! -e ran-vet-0

reset_state
mkdir nested
(cd nested && ../task verify)
for result in checked ran-vet-0 ran-build-0 ran-test-0 ran-test-1; do
    test -f "$result"
done

export THINMINT_ADMISSION=
reset_state
expect 2 test

export THINMINT_ADMISSION='./queue tool'
reset_state
expect 2 test

export THINMINT_ADMISSION="$PWD/queue tool"
for refused in fmt:check vet build test test:race; do
    reset_state
    export REFUSE_STEP="$refused"
    expect 37 verify
    seen_refused=0
    for step in fmt:check vet build test test:race; do
        marker=$(marker_for "$step")
        if [ "$step" = "$refused" ]; then
            seen_refused=1
        fi
        if [ "$seen_refused" = 0 ]; then
            test -f "$marker"
        else
            test ! -e "$marker"
        fi
    done

    reset_state
    expect 37 "$refused"
    for result in checked ran-vet-0 ran-build-0 ran-test-0 ran-test-1; do
        test ! -e "$result"
    done
    unset REFUSE_STEP
done

reset_state
expect 2 test --
expect 0 test:status
expect 2 test:cancel -- ab12
test ! -e cancelled
expect 0 test:cancel -- ab12 --reason 'confirmed stall'
test -e status; test -e cancelled

reset_state
export GO_EXIT=19 SELECT='^TestCases$/spaces and [a-z]*$'
expect 19 test -- ./pkg -run "$SELECT"
test -e ran-test-0

reset_state
expect 19 test:race -- ./pkg -run "$SELECT"
test -e ran-test-1
