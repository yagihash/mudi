package state

// DraftKind is where the draft of a new issue is.
type DraftKind int

const (
	DraftNone     DraftKind = iota // there is no draft
	DraftWriting                   // claude works on it
	DraftQuestion                  // claude asks the user something
	DraftReady                     // there is a title and a body to create
	DraftFailed                    // the last run failed; it can be run again
)

// Draft is the draft of a new issue. launch.Drafts.Load makes it.
type Draft struct {
	Kind DraftKind
	// Request is what the user first asked for (every kind but DraftNone).
	Request string
	// Sent is the user's answer or request for changes that the run is, or
	// was, for (DraftWriting and DraftFailed); empty when it was the request.
	// In DraftQuestion and DraftReady it is the words of a failed run the user
	// went back from, to be edited and sent again.
	Sent string
	// Question is what claude asks (DraftQuestion). Title, Body and
	// Assumptions are the issue and what claude decided without the user
	// having said so (DraftReady). In DraftWriting and DraftFailed they are
	// the question or draft Sent is about.
	Question    string
	Title       string
	Body        string
	Assumptions []string
	// Reason is why the run failed (DraftFailed).
	Reason string
}
