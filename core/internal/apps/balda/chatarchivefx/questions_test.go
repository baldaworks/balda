//go:build unit || (!integration && !e2e)

package chatarchivefx

import (
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/actorcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
)

func TestPrivateQuestionDoesNotInheritPublicArchive(t *testing.T) {
	a := &questionArchive{}
	for _, test := range []struct {
		name, target string
		private      bool
	}{{"permission", actorcmd.ActorTypePermission, false}, {"private conversation", actorcmd.ActorTypeSession, true}, {"goal", actorcmd.ActorTypeGoalkeeper, false}} {
		t.Run(test.name, func(t *testing.T) {
			interaction, err := a.BindQuestion(t.Context(), questioncmd.InteractionContext{SessionID: "public", ArchiveID: "epoch", Private: test.private}, questioncmd.ResumeTarget{To: test.target + ":public"})
			if err != nil || interaction.ArchiveID != "" {
				t.Fatalf("private answer can enter archive: %+v,%v", interaction, err)
			}
			if err := a.RecordAnswer(t.Context(), interaction, "q", questioncmd.InboundReply{Text: "allow once"}); err != nil {
				t.Fatalf("private answer recording blocked settlement: %v", err)
			}
		})
	}
}
