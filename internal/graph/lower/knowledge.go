package lower

// knowledge says what is known of a value: what it holds, how long it is and
// what a check states of it. It never looks at a path.
type knowledge struct {
	*maker
	kinds
}
