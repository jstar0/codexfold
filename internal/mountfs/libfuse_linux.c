//go:build linux && fuse && fuse3 && cgo

#include <string.h>

void *__real_dlopen(const char *path, int flags);

// The linker sends every dlopen call of this program here.
void *__wrap_dlopen(const char *path, int flags) {
	void *library = __real_dlopen(path, flags);
	if (library == NULL && path != NULL && strcmp(path, "libfuse3.so.3") == 0)
		library = __real_dlopen("libfuse3.so.4", flags);
	return library;
}
