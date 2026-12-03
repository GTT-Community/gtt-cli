package app

// Compatibility with a Bootstrap released before its catalog declared the doors (contract.v1): what `gtt` offered
// through each door then, and nothing that has been added since. It goes when those releases are no longer served.

var legacy = map[string][]string{
	OpBacklogSet: {DoorSonar}, OpInboxAdd: {DoorSonar}, OpPendingAnswer: {DoorSonar}, OpSonarPrefs: {DoorSonar},
	OpConsultSet: {DoorSonar}, OpNotesAdd: {DoorSonar}, OpNotesLink: {DoorSonar},
	OpSonarSnapshot: {DoorMCP}, OpFindingsList: {DoorMCP}, OpCodeMap: {DoorMCP},
}

func legacyDoors(_, op string) []string { return legacy[op] }

// Operations the page sends, by name: what `mapAct` knows how to turn into a request.
const (
	OpBacklogSet    = "backlog.set"
	OpInboxAdd      = "inbox.add"
	OpPendingAnswer = "pending.answer"
	OpSonarPrefs    = "sonar.prefs"
	OpConsultSet    = "consult.set" // the person's own thread in Claude web (their state, no authority)
	OpNotesAdd      = "notes.add"   // the person's own notebook: it has no authority and starts nothing
	OpNotesLink     = "notes.link"  // writes in a note the idea it became; the idea itself is made by inbox.add
)

// optionalOps are operations of the page that a Bootstrap may lack and still be served: what they bring is missing
// from the page, and everything else works as before.
var optionalOps = map[string]bool{OpConsultSet: true, OpNotesAdd: true, OpNotesLink: true}
