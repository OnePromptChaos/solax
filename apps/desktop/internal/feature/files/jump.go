package files

const maxJumpHistory = 100

type JumpLocation struct {
	MachineID string
	Path      string
	Line      int
	Col       int
	InPanel   bool
}

func (l JumpLocation) valid() bool {
	return l.MachineID != "" && l.Path != ""
}

func (l JumpLocation) sameSpot(other JumpLocation) bool {
	return l.MachineID == other.MachineID && l.Path == other.Path && l.Line == other.Line
}

type JumpStack struct {
	OnChange func()

	back    []JumpLocation
	forward []JumpLocation
}

func NewJumpStack() *JumpStack {
	return &JumpStack{}
}

func (j *JumpStack) Push(loc JumpLocation) {
	if !loc.valid() {
		return
	}
	hadForward := len(j.forward) > 0
	j.forward = j.forward[:0]
	if n := len(j.back); n > 0 && j.back[n-1].sameSpot(loc) {
		changed := hadForward || j.back[n-1] != loc
		j.back[n-1] = loc
		if changed {
			j.notify()
		}
		return
	}
	j.back = appendJumpEntry(j.back, loc)
	j.notify()
}

func (j *JumpStack) Back(cur JumpLocation) (JumpLocation, bool) {
	if len(j.back) == 0 {
		return JumpLocation{}, false
	}
	last := len(j.back) - 1
	target := j.back[last]
	j.back = j.back[:last]
	if cur.valid() {
		j.forward = pushDedupJump(j.forward, cur)
	}
	j.notify()
	return target, true
}

func (j *JumpStack) Forward(cur JumpLocation) (JumpLocation, bool) {
	if len(j.forward) == 0 {
		return JumpLocation{}, false
	}
	last := len(j.forward) - 1
	target := j.forward[last]
	j.forward = j.forward[:last]
	if cur.valid() {
		j.back = pushDedupJump(j.back, cur)
	}
	j.notify()
	return target, true
}

func (j *JumpStack) CanBack() bool {
	return len(j.back) > 0
}

func (j *JumpStack) CanForward() bool {
	return len(j.forward) > 0
}

func (j *JumpStack) Clear() {
	if len(j.back) == 0 && len(j.forward) == 0 {
		return
	}
	j.back = nil
	j.forward = nil
	j.notify()
}

func (j *JumpStack) notify() {
	if j.OnChange != nil {
		j.OnChange()
	}
}

func pushDedupJump(stack []JumpLocation, loc JumpLocation) []JumpLocation {
	if n := len(stack); n > 0 && stack[n-1].sameSpot(loc) {
		stack[n-1] = loc
		return stack
	}
	return appendJumpEntry(stack, loc)
}

func appendJumpEntry(stack []JumpLocation, loc JumpLocation) []JumpLocation {
	stack = append(stack, loc)
	if len(stack) > maxJumpHistory {
		copy(stack, stack[len(stack)-maxJumpHistory:])
		stack = stack[:maxJumpHistory]
	}
	return stack
}
