package graph

/*
#include <stddef.h>
extern void ts_set_allocator(void *(*)(size_t), void *(*)(size_t, size_t),
                             void *(*)(void *, size_t), void (*)(void *));
static void use_native_allocator(void) {
    ts_set_allocator(NULL, NULL, NULL, NULL);
}
*/
import "C"

// The Go binding installs process-wide callbacks even for libc allocation.
// Restore Tree-sitter's own allocator once, before any parser is created,
// to avoid a round trip through Go for every allocation and free.
func init() { C.use_native_allocator() }
