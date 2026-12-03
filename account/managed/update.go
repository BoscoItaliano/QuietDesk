package managed

import (
	"errors"
	"io/fs"
	"path/filepath"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
)

const UpdateRequestFile = "update-request.json"
const UpdateReplyFile = "update-reply.json"

type LocalUpdateRequest struct {
	ID string `json:"id"`
	wire.ManagedUpdateRequest
}

type LocalUpdateReply struct {
	ID string `json:"id"`
	wire.ManagedUpdateReply
	Error *kernel.Error `json:"error,omitempty"`
}

// ProcessUpdate forwards an administrator's local request. Only the existing
// desktop installer is responsible for modifying the protected installation.
func ProcessUpdate(control, private string, binding int64, exchange func(wire.ManagedUpdateRequest) (wire.ManagedUpdateReply, error)) error {
	var request LocalUpdateRequest
	if err := Read(filepath.Join(control, UpdateRequestFile), &request); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	path := filepath.Join(private, UpdateReplyFile)
	var previous LocalUpdateReply
	if err := Read(path, &previous); err == nil && previous.ID == request.ID {
		return nil
	}
	request.Binding = binding
	result, err := exchange(request.ManagedUpdateRequest)
	reply := LocalUpdateReply{ID: request.ID, ManagedUpdateReply: result}
	if err != nil {
		public := kernel.PublicError(err)
		reply.Error = &public
	}
	return Write(path, reply)
}
