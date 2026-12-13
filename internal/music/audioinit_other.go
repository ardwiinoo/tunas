//go:build !windows

package music

func newAudioWatch() *AudioWatch { return &AudioWatch{} } // no audio sessions off Windows: the watch does nothing
