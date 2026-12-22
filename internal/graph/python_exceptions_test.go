package graph

import (
	"strings"
	"testing"
)

// The published hierarchy, transcribed independently of the lookup table.
const documentedPythonHierarchy = `
BaseException
  GeneratorExit
  KeyboardInterrupt
  SystemExit
  Exception
    ArithmeticError
      FloatingPointError
      OverflowError
      ZeroDivisionError
    AssertionError
    AttributeError
    BufferError
    EOFError
    ImportError
      ModuleNotFoundError
    LookupError
      IndexError
      KeyError
    MemoryError
    NameError
      UnboundLocalError
    OSError
      BlockingIOError
      ChildProcessError
      ConnectionError
        BrokenPipeError
        ConnectionAbortedError
        ConnectionRefusedError
        ConnectionResetError
      FileExistsError
      FileNotFoundError
      InterruptedError
      IsADirectoryError
      NotADirectoryError
      PermissionError
      ProcessLookupError
      TimeoutError
    ReferenceError
    RuntimeError
      NotImplementedError
      RecursionError
    StopAsyncIteration
    StopIteration
    SyntaxError
      IndentationError
        TabError
    SystemError
    TypeError
    ValueError
      UnicodeError
        UnicodeDecodeError
        UnicodeEncodeError
        UnicodeTranslateError
    Warning
      BytesWarning
      DeprecationWarning
      EncodingWarning
      FutureWarning
      ImportWarning
      PendingDeprecationWarning
      ResourceWarning
      RuntimeWarning
      SyntaxWarning
      UnicodeWarning
      UserWarning
`

func TestPythonBuiltinExceptionPairs(t *testing.T) {
	ancestors := map[string]map[string]bool{}
	var stack []string
	for _, line := range strings.Split(strings.TrimSpace(documentedPythonHierarchy), "\n") {
		name := strings.TrimSpace(line)
		depth := (len(line) - len(name)) / 2
		stack = append(stack[:depth], name)
		ancestors[name] = map[string]bool{}
		for _, a := range stack {
			ancestors[name][a] = true
		}
	}
	for _, alias := range []string{"IOError", "EnvironmentError"} {
		ancestors[alias] = ancestors["OSError"]
	}
	var known []string
	for name := range ancestors {
		if name != "BaseException" && name != "Exception" {
			known = append(known, name)
			if !isKnownNarrowPythonBuiltin(name) {
				t.Errorf("%s is documented but unknown", name)
			}
		}
	}
	for name := range pythonExceptionParents {
		if ancestors[name] == nil {
			t.Errorf("%s is known but undocumented", name)
		}
	}
	osNames := map[string]bool{"OSError": true, "IOError": true, "EnvironmentError": true}
	for _, raised := range known {
		for _, expected := range known {
			want := clauseNo
			if ancestors[raised][expected] || osNames[expected] && ancestors[raised]["OSError"] {
				want = clauseDefinite
			}
			switch {
			case osNames[raised] && !osNames[expected] && ancestors[expected]["OSError"]:
				want = clauseUncertain // the constructor selects a subclass by errno
			case strings.HasPrefix(raised, "Unicode") && strings.HasSuffix(raised, "Error") && raised != "UnicodeError" && (want == clauseDefinite || expected == "TypeError"):
				want = clauseUncertain // the constructor rejects missing fields
			}
			if got := matchPythonBuiltin(expected, raised); got != want {
				t.Errorf("raise %s under raises(%s) = %v, want %v", raised, expected, got, want)
			}
		}
	}
	for _, name := range []string{"Exception", "BaseException", "ExceptionGroup", "QuotaError"} {
		if isKnownNarrowPythonBuiltin(name) {
			t.Errorf("%s must not be a known narrow builtin", name)
		}
	}
}
