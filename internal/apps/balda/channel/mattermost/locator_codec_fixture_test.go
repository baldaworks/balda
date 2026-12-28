package mattermost

// Shared sample values for locator tests. They are constants so repeated string
// literals do not drift between assertions.
const (
	testTeamID      = "team-1"
	testChannelID   = "channel-1"
	testDMChannelID = "dm-channel-1"
	testUserID      = "user-1"
	// testCommandToken is the slash-command token used by the command server
	// tests. It is deliberately a plain literal: the receiver compares tokens,
	// it does not sign them.
	testCommandToken = "slash-command-token-1"
)
