package music

// The memory of the player window is counted from the processes of its Job Object, and only those
// (Fase 22f). The report "1219 MB (15 proses)" came from a search by command line; the Job gives the
// processes the host really started, so that the owner's own Edge can never be in the sum.

// memProbe reads the memory of one process: its working set and its private bytes. ok is false for a
// process that has ended.
type memProbe func(pid uint32) (workingSet, private uint64, ok bool)

// SumJobMemory adds up the memory (in MB) of the given processes, which are the members of the Job.
// A process that is not in the list is never asked about, so it is never counted.
func SumJobMemory(pids []uint32, probe memProbe) (wsMB, privMB, n int) {
	var ws, pr uint64
	for _, pid := range pids {
		w, p, ok := probe(pid)
		if !ok {
			continue
		}
		ws, pr, n = ws+w, pr+p, n+1
	}
	return int(ws >> 20), int(pr >> 20), n
}
