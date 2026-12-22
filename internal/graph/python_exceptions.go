package graph

// pythonExceptionParents is the documented single-inheritance hierarchy of
// Python's builtin exceptions below Exception and BaseException.
// https://docs.python.org/3/library/exceptions.html#exception-hierarchy
var pythonExceptionParents = map[string]string{
	"GeneratorExit":     "BaseException",
	"KeyboardInterrupt": "BaseException",
	"SystemExit":        "BaseException",

	"ArithmeticError":    "Exception",
	"FloatingPointError": "ArithmeticError",
	"OverflowError":      "ArithmeticError",
	"ZeroDivisionError":  "ArithmeticError",

	"AssertionError":      "Exception",
	"AttributeError":      "Exception",
	"BufferError":         "Exception",
	"EOFError":            "Exception",
	"ImportError":         "Exception",
	"ModuleNotFoundError": "ImportError",
	"LookupError":         "Exception",
	"IndexError":          "LookupError",
	"KeyError":            "LookupError",
	"MemoryError":         "Exception",
	"NameError":           "Exception",
	"UnboundLocalError":   "NameError",

	"OSError":                "Exception",
	"BlockingIOError":        "OSError",
	"ChildProcessError":      "OSError",
	"ConnectionError":        "OSError",
	"BrokenPipeError":        "ConnectionError",
	"ConnectionAbortedError": "ConnectionError",
	"ConnectionRefusedError": "ConnectionError",
	"ConnectionResetError":   "ConnectionError",
	"FileExistsError":        "OSError",
	"FileNotFoundError":      "OSError",
	"InterruptedError":       "OSError",
	"IsADirectoryError":      "OSError",
	"NotADirectoryError":     "OSError",
	"PermissionError":        "OSError",
	"ProcessLookupError":     "OSError",
	"TimeoutError":           "OSError",

	"ReferenceError":      "Exception",
	"RuntimeError":        "Exception",
	"NotImplementedError": "RuntimeError",
	"RecursionError":      "RuntimeError",
	"StopAsyncIteration":  "Exception",
	"StopIteration":       "Exception",
	"SyntaxError":         "Exception",
	"IndentationError":    "SyntaxError",
	"TabError":            "IndentationError",
	"SystemError":         "Exception",
	"TypeError":           "Exception",

	"ValueError":            "Exception",
	"UnicodeError":          "ValueError",
	"UnicodeDecodeError":    "UnicodeError",
	"UnicodeEncodeError":    "UnicodeError",
	"UnicodeTranslateError": "UnicodeError",

	"Warning":                   "Exception",
	"BytesWarning":              "Warning",
	"DeprecationWarning":        "Warning",
	"EncodingWarning":           "Warning",
	"FutureWarning":             "Warning",
	"ImportWarning":             "Warning",
	"PendingDeprecationWarning": "Warning",
	"ResourceWarning":           "Warning",
	"RuntimeWarning":            "Warning",
	"SyntaxWarning":             "Warning",
	"UnicodeWarning":            "Warning",
	"UserWarning":               "Warning",
}

// canonicalPythonException resolves the names Python binds to OSError itself.
func canonicalPythonException(name string) string {
	if name == "IOError" || name == "EnvironmentError" {
		return "OSError"
	}
	return name
}

func isKnownNarrowPythonBuiltin(name string) bool {
	return pythonExceptionParents[canonicalPythonException(name)] != ""
}

// pythonSubclass reports whether known builtin sub is sup or derives from it.
func pythonSubclass(sub, sup string) bool {
	sup = canonicalPythonException(sup)
	for name := canonicalPythonException(sub); name != ""; name = pythonExceptionParents[name] {
		if name == sup {
			return true
		}
	}
	return false
}

// matchPythonBuiltin compares an explicitly raised builtin with one expected
// builtin. Both names must be known.
func matchPythonBuiltin(expected, raised string) clauseMatchKind {
	expected, raised = canonicalPythonException(expected), canonicalPythonException(raised)
	switch raised {
	case "UnicodeDecodeError", "UnicodeEncodeError", "UnicodeTranslateError":
		// Construction raises TypeError unless every field is supplied.
		if expected == "TypeError" || pythonSubclass(raised, expected) {
			return clauseUncertain
		}
	case "OSError":
		// OSError(errno, message) constructs the subclass for that errno.
		if expected != raised && pythonSubclass(expected, raised) {
			return clauseUncertain
		}
	}
	if pythonSubclass(raised, expected) {
		return clauseDefinite
	}
	return clauseNo
}
