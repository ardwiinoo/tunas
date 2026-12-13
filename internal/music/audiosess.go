package music

// AudioSession is what the agent knows of one audio session of the player: the process that owns it,
// how loud it is right now, and the volume and mute of the session itself (not of the master volume).
type AudioSession struct {
	PID    uint32
	Peak   float32 // IAudioMeterInformation::GetPeakValue, 0 to 1
	Volume float32 // ISimpleAudioVolume master volume of this session, 0 to 1
	Muted  bool
}

// AudioSessions reads and repairs audio sessions. Both calls take the set of process ids of the
// player's Job: a session of any other process is never read and never changed (Fase 22g).
type AudioSessions interface {
	Read(pids map[uint32]bool) ([]AudioSession, error)
	// Repair un-mutes the sessions of those processes and sets their volume to 1.0. It returns how many
	// it changed. It does not touch the master volume, the output device or the sessions of other programs.
	Repair(pids map[uint32]bool) (int, error)
}
