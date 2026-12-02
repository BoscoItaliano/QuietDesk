package managed

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
)

const DeploymentFile = "deployment.json"
const DeploymentResultFile = "deployment-result.json"

type DeploymentResult struct {
	InviteID string                         `json:"inviteId,omitempty"`
	State    string                         `json:"state"`
	Code     string                         `json:"code,omitempty"`
	Receipt  *wire.MachineEnrollmentReceipt `json:"receipt,omitempty"`
}

// ProcessDeployment is called by the managed worker with its current machine
// credential. A durable receipt survives restarts and duplicate file delivery.
func ProcessDeployment(control, private, machine string, version int64, enroll func(wire.MachineEnrollmentRequest) (wire.MachineEnrollmentReceipt, error)) error {
	request, err := readDeployment(filepath.Join(control, DeploymentFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	resultPath := filepath.Join(private, DeploymentResultFile)
	result := DeploymentResult{InviteID: request.InviteID}
	switch {
	case err != nil:
		result.State, result.Code = "rejected", kernel.ErrInvalid.Code
	case machine != request.MachineID || version != request.MachineVersion:
		result.State, result.Code = "rejected", "machine_mismatch"
	default:
		var previous DeploymentResult
		if Read(resultPath, &previous) == nil && previous.Receipt != nil &&
			previous.Receipt.InviteID == request.InviteID && previous.Receipt.MachineID == machine &&
			previous.Receipt.MachineVersion == version && previous.Receipt.OrganizationID == request.OrganizationID &&
			previous.Receipt.GroupID == request.GroupID {
			return nil
		}
		receipt, err := enroll(request)
		if err == nil {
			result.State, result.Receipt = "enrolled", &receipt
		} else {
			code := kernel.PublicError(err).Code
			result.State, result.Code = "pending", kernel.ErrInternal.Code
			switch wire.ErrorCode(code) {
			case wire.ErrorCode(kernel.ErrNetwork.Code), wire.CodeRateLimited, wire.CodeUnavailable:
				result.Code = code
			case wire.CodeTokenInvalid, wire.CodeExpired, wire.CodeDeviceRevoked, wire.CodeAccountDisabled,
				wire.CodeBadRequest, wire.CodeOrganizationConflict, wire.CodeNotFound:
				result.State, result.Code = "rejected", code
			}
		}
	}
	return Write(resultPath, result)
}

func readDeployment(path string) (wire.MachineEnrollmentRequest, error) {
	var request wire.MachineEnrollmentRequest
	f, err := os.Open(path)
	if err != nil {
		return request, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(data) > 4096 {
		return request, kernel.ErrInvalid
	}
	// Keep the invite out of decoder errors and clear the input buffer.
	defer clear(data)
	if err := json.Unmarshal(data, &request); err != nil || !wire.ValidUUID(request.InviteID) {
		return wire.MachineEnrollmentRequest{}, kernel.ErrInvalid
	}
	return request, nil
}
