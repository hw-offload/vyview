package demo

// VRRPView summarizes one VRRP group on a router that hears no heartbeats of
// its own: what this router knows, what it cannot know, and what to check.
type VRRPView struct {
	Tone, Headline, Detail string
	Facts                  []VRRPFact
	Takeover               *VRRPTakeover
}

// VRRPFact is one statement; Command, when set, follows Detail as code and After closes the sentence.
type VRRPFact struct {
	Tone, Title, Detail, Command, After string
}

// VRRPTakeover is how long a working standby waits before it takes the address,
// and the last recorded time another router was ACTIVE.
type VRRPTakeover struct {
	Note           string
	Waits          []VRRPWait
	LastTitle, Ago string
	Last           []string
}

// VRRPWait is one calculated takeover time; Pct is its share of the longest possible wait.
type VRRPWait struct {
	Label, Time, Detail string
	Pct                 float64
}
