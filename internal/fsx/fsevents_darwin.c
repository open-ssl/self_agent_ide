#include <CoreServices/CoreServices.h>
#include "fsevents_darwin.h"

extern void fsxCallback(uintptr_t id, int n, char **paths, uint32_t *flags);

static void fsxStreamCallback(ConstFSEventStreamRef s, void *info, size_t n, void *paths,
                              const FSEventStreamEventFlags flags[], const FSEventStreamEventId ids[]) {
	fsxCallback((uintptr_t)info, (int)n, (char **)paths, (uint32_t *)flags);
}

void *fsxStart(uintptr_t id, const char *path) {
	CFStringRef p = CFStringCreateWithCString(NULL, path, kCFStringEncodingUTF8);
	if (p == NULL) return NULL;
	CFArrayRef arr = CFArrayCreate(NULL, (const void **)&p, 1, &kCFTypeArrayCallBacks);
	CFRelease(p);
	FSEventStreamContext ctx = {0, (void *)id, NULL, NULL, NULL};
	FSEventStreamRef s = FSEventStreamCreate(NULL, fsxStreamCallback, &ctx, arr, kFSEventStreamEventIdSinceNow, 0.1,
		kFSEventStreamCreateFlagFileEvents | kFSEventStreamCreateFlagNoDefer | kFSEventStreamCreateFlagWatchRoot);
	CFRelease(arr);
	if (s == NULL) return NULL;
	dispatch_queue_t q = dispatch_queue_create("selfide.fsevents", DISPATCH_QUEUE_SERIAL);
	FSEventStreamSetDispatchQueue(s, q);
	if (!FSEventStreamStart(s)) {
		FSEventStreamInvalidate(s);
		FSEventStreamRelease(s);
		dispatch_release(q);
		return NULL;
	}
	return (void *)s;
}

void fsxStop(void *stream) {
	FSEventStreamRef s = (FSEventStreamRef)stream;
	FSEventStreamStop(s);
	FSEventStreamInvalidate(s);
	FSEventStreamRelease(s);
}
