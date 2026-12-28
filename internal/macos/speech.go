//go:build darwin

package macos

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AVFoundation -framework Speech
#import <Foundation/Foundation.h>
#import <AVFoundation/AVFoundation.h>
#import <Speech/Speech.h>
#include <stdlib.h>

static AVAudioEngine *engine;
static SFSpeechAudioBufferRecognitionRequest *rreq;
static SFSpeechRecognizer *rrec;
static SFSpeechRecognitionTask *rtask;
static NSString *curText = @"";
static NSString *curFail = nil;
static BOOL curFinal = NO;
static NSObject *lk;

static char* errStr(NSString *s) { return strdup(s.UTF8String); }

static int micAccess(void) {
	AVAuthorizationStatus st = [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
	if (st == AVAuthorizationStatusAuthorized) return 1;
	if (st != AVAuthorizationStatusNotDetermined) return 0;
	dispatch_semaphore_t sem = dispatch_semaphore_create(0);
	__block BOOL ok = NO;
	[AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL granted) { ok = granted; dispatch_semaphore_signal(sem); }];
	dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 60 * NSEC_PER_SEC));
	return ok ? 1 : 0;
}

static void recTeardown(void) {
	if (engine != nil) { [engine.inputNode removeTapOnBus:0]; [engine stop]; engine = nil; }
	if (rreq != nil) { [rreq endAudio]; }
}

// Live recording: AVAudioEngine feeds Apple Speech; partial results are polled via recPartial.
static char* recStart(const char *locale) {
	@autoreleasepool {
		if (lk == nil) lk = [NSObject new];
		if (engine != nil) return NULL;
		if (!micAccess()) return errStr(@"Microphone access is denied (System Settings → Privacy & Security → Microphone)");
		__block SFSpeechRecognizerAuthorizationStatus st = [SFSpeechRecognizer authorizationStatus];
		if (st == SFSpeechRecognizerAuthorizationStatusNotDetermined) {
			dispatch_semaphore_t auth = dispatch_semaphore_create(0);
			[SFSpeechRecognizer requestAuthorization:^(SFSpeechRecognizerAuthorizationStatus s) { st = s; dispatch_semaphore_signal(auth); }];
			dispatch_semaphore_wait(auth, dispatch_time(DISPATCH_TIME_NOW, 60 * NSEC_PER_SEC));
		}
		if (st != SFSpeechRecognizerAuthorizationStatusAuthorized) return errStr(@"Speech recognition is not allowed (System Settings → Privacy & Security → Speech Recognition)");
		NSLocale *loc = strlen(locale) ? [NSLocale localeWithLocaleIdentifier:[NSString stringWithUTF8String:locale]] : [NSLocale currentLocale];
		rrec = [[SFSpeechRecognizer alloc] initWithLocale:loc];
		if (rrec == nil || !rrec.available) return errStr(@"Speech recognition is unavailable for this language");
		rrec.queue = [[NSOperationQueue alloc] init];
		rreq = [[SFSpeechAudioBufferRecognitionRequest alloc] init];
		rreq.shouldReportPartialResults = YES;
		if (rrec.supportsOnDeviceRecognition) rreq.requiresOnDeviceRecognition = YES;
		rreq.addsPunctuation = YES;
		@synchronized (lk) { curText = @""; curFail = nil; curFinal = NO; }
		rtask = [rrec recognitionTaskWithRequest:rreq resultHandler:^(SFSpeechRecognitionResult *r, NSError *e) {
			@synchronized (lk) {
				if (r == nil && e != nil) NSLog(@"[dictation] SR error: %@ (%ld) %@", e.domain, (long)e.code, e.localizedDescription);
				if (r != nil) NSLog(@"[dictation] SR result: final=%d text=%@", r.isFinal, r.bestTranscription.formattedString);
				if (r != nil) { curText = r.bestTranscription.formattedString ?: @""; if (r.isFinal) curFinal = YES; }
				if (e != nil) { curFail = e.localizedDescription; curFinal = YES; }
			}
		}];
		engine = [[AVAudioEngine alloc] init];
		AVAudioInputNode *in = engine.inputNode;
		AVAudioFormat *fmt = [in outputFormatForBus:0];
		SFSpeechAudioBufferRecognitionRequest *rq = rreq;
		__block long tapCount = 0;
		[in installTapOnBus:0 bufferSize:2048 format:fmt block:^(AVAudioPCMBuffer *buf, AVAudioTime *when) {
			if (++tapCount % 50 == 1) NSLog(@"[dictation] tap #%ld frames=%d format=%@", tapCount, (int)buf.frameLength, buf.format);
			[rq appendAudioPCMBuffer:buf];
		}];
		NSLog(@"[dictation] start locale=%@ available=%d onDevice=%d inputFormat=%@", loc, rrec.available, rrec.supportsOnDeviceRecognition, fmt);
		NSError *err = nil;
		[engine prepare];
		if (![engine startAndReturnError:&err]) { recTeardown(); engine = nil; [rtask cancel]; return errStr(err.localizedDescription ?: @"Cannot open the microphone"); }
		return NULL;
	}
}

static int recActive(void) { return engine != nil ? 1 : 0; }

// Current transcript (partial or final); *out is malloc'ed.
static char* recPartial(void) {
	@synchronized (lk) { return strdup((curText ?: @"").UTF8String); }
}

// Stops recording, waits for the final result. *out gets the text; return is an error or NULL.
static char* recStopTranscribe(char **out) {
	@autoreleasepool {
		if (engine == nil) return errStr(@"Not recording");
		recTeardown();
		engine = nil;
		for (int i = 0; i < 300; i++) {
			@synchronized (lk) { if (curFinal) break; }
			[NSThread sleepForTimeInterval:0.1];
		}
		NSString *text, *failure;
		@synchronized (lk) { text = curText; failure = curFail; }
		rtask = nil; rreq = nil; rrec = nil;
		if (text.length == 0 && failure != nil) return errStr(failure);
		*out = strdup(text.UTF8String);
		return NULL;
	}
}

static void recCancel(void) {
	if (engine != nil) { recTeardown(); engine = nil; }
	[rtask cancel]; rtask = nil; rreq = nil; rrec = nil;
}
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"
)

// Dictation without the system dictation UI (no start/stop sounds): the app records the
// microphone itself and Apple Speech transcribes the recording when it stops.
var dictMu sync.Mutex

// DictationStart begins recording (no-op when already recording).
func DictationStart(locale string) error {
	cl := C.CString(locale)
	defer C.free(unsafe.Pointer(cl))
	dictMu.Lock()
	defer dictMu.Unlock()
	if msg := C.recStart(cl); msg != nil {
		defer C.free(unsafe.Pointer(msg))
		return errors.New(C.GoString(msg))
	}
	return nil
}

// DictationActive reports whether a recording is running.
func DictationActive() bool {
	dictMu.Lock()
	defer dictMu.Unlock()
	return C.recActive() == 1
}

// DictationStop ends the recording and returns its text. locale: e.g. "ru-RU", "en-US".
func DictationStop(locale string) (string, error) {
	dictMu.Lock()
	defer dictMu.Unlock()
	_ = locale
	var out *C.char
	if msg := C.recStopTranscribe(&out); msg != nil {
		defer C.free(unsafe.Pointer(msg))
		return "", errors.New(C.GoString(msg))
	}
	defer C.free(unsafe.Pointer(out))
	return C.GoString(out), nil
}

// DictationCancel drops a running recording.
func DictationCancel() {
	dictMu.Lock()
	defer dictMu.Unlock()
	C.recCancel()
}

// DictationPartial returns the transcript so far while recording.
func DictationPartial() string {
	p := C.recPartial()
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}
