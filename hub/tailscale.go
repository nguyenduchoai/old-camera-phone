package hub

import (
	"context"
	"errors"

	"tailscale.com/client/local"
)

// Tailscale nhận diện thiết bị gọi tới qua chính nút Tailscale nhúng trong trạm.
type Tailscale struct{ Client *local.Client }

func (t Tailscale) Identify(ctx context.Context, remoteAddr string) (Identity, error) {
	who, err := t.Client.WhoIs(ctx, remoteAddr)
	if err != nil {
		return Identity{}, err
	}
	if who.Node == nil || who.Node.StableID.IsZero() {
		return Identity{}, errors.New("Tailscale không trả mã thiết bị")
	}
	id := Identity{NodeID: string(who.Node.StableID), NodeName: who.Node.ComputedName, Tags: who.Node.Tags}
	// Thiết bị gắn tag không thuộc về ai; Tailscale điền một tên chung cho chúng.
	if !who.Node.IsTagged() && who.UserProfile != nil {
		id.Login = who.UserProfile.LoginName
	}
	return id, nil
}

func (t Tailscale) Paths(ctx context.Context) (map[string]string, error) {
	st, err := t.Client.Status(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(st.Peer))
	for _, p := range st.Peer {
		out[string(p.ID)] = pathOf(p)
	}
	return out, nil
}
