package overlay

import "time"

// The watering game on the character (PRD Fase 12f): the growth stage and the
// watering animation. The state itself lives on the server and in the agent.

// WaterFor is how long the watering animation lasts: the can slides in and tips,
// drops fall, the leaf freshens, a small hop.
const WaterFor = time.Duration(WaterAnimLength) * time.Millisecond

// SetStage sets the growth stage 1..6; 0 shows the plain Tunas.
func (p *Presenter) SetStage(stage int) {
	if stage < 0 || stage > StageFlowering {
		stage = 0
	}
	p.Stage = stage
}

// StartWater starts the watering animation.
func (p *Presenter) StartWater(now time.Time) {
	if p.NoAnimations {
		return
	}
	p.waterAt = now
	p.hopAt = now.Add(WaterFor - HopFor) // the happy hop at the end
}

// Watering reports whether the animation is running at now.
func (p *Presenter) Watering(now time.Time) bool {
	return !p.waterAt.IsZero() && !p.NoAnimations && now.Sub(p.waterAt) >= 0 && now.Sub(p.waterAt) < WaterFor
}

// waterLook is the pose during the pour: still thirsty while the can tips,
// fresh from halfway on.
func (p *Presenter) waterLook(now time.Time) (Look, bool) {
	if !p.Watering(now) {
		return Look{}, false
	}
	el := now.Sub(p.waterAt)
	prog := float64(el) / float64(WaterFor)
	l := Look{Form: p.Form, T: el.Seconds(), Water: prog}
	if isThirsty(p.Form) && prog >= 0.5 {
		l.Form = "biasa"
	}
	return l, true
}
