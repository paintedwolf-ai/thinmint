package lower

// state is where the walk of one test is and what holds there. It reads no
// source.
type state struct {
	*Lowerer
	*maker
	relies *reliance
	*family
	*memory
	knowledge
	scope

	runners  []string // the framework that runs the test, if it is known
	handling *failure // what the innermost handler caught
	replaced bool     // a double may answer in the place of any function
	lasting  string   // why, if that is so from the start
}

// walker reads the source of one test.
type walker struct{ state }
