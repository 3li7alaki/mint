package floor

import "encoding/json"

// ReviewPayload is the shared stdin contract for acceptance checkers and review commands.
func ReviewPayload(input Input) ([]byte, error) {
	payload := struct {
		SchemaVersion int      `json:"schemaVersion"`
		Spec          string   `json:"spec"`
		ChangedFiles  []string `json:"changedFiles"`
		Patch         string   `json:"patch"`
		Gates         struct {
			OK                    bool     `json:"ok"`
			Mode                  string   `json:"mode"`
			Reverted              []string `json:"reverted"`
			CandidateTree         string   `json:"candidateTree,omitempty"`
			GradedTree            string   `json:"gradedTree,omitempty"`
			PreparedTree          string   `json:"preparedTree,omitempty"`
			PrepareChangedSources bool     `json:"prepareChangedSources,omitempty"`
		} `json:"gates"`
	}{SchemaVersion: 1, Spec: input.Spec, ChangedFiles: input.ChangedFiles, Patch: input.Patch}
	if payload.ChangedFiles == nil {
		payload.ChangedFiles = []string{}
	}
	payload.Gates.Reverted = []string{}
	if input.Gates != nil {
		payload.Gates.OK = input.Gates.OK
		payload.Gates.Mode = input.Gates.GateMode
		payload.Gates.Reverted = append(payload.Gates.Reverted, input.Gates.Reverted...)
		payload.Gates.CandidateTree = input.Gates.CandidateTree
		payload.Gates.GradedTree = input.Gates.GradedTree
		payload.Gates.PreparedTree = input.Gates.PreparedTree
		payload.Gates.PrepareChangedSources = input.Gates.PrepareChangedSources
	}
	return json.Marshal(payload)
}
