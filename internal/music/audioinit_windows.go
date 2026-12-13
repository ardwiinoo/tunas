//go:build windows

package music

func newAudioWatch() *AudioWatch { return &AudioWatch{Sess: systemAudio()} }
