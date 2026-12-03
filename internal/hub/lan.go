package hub

import (
	"net/http"
	"time"

	p "lever/internal/remoteproto"
)

// A headless executor may verify the named personal controller without
// acquiring permission to browse the space's device directory.
func (h *Hub) personalController(w http.ResponseWriter, r *http.Request, a principal) error {
	var d p.Device
	err := h.rdb().QueryRowContext(r.Context(), `SELECT d.id,d.pub,d.name FROM devices d JOIN spaces s ON s.id=d.space_id
WHERE s.kind='personal' AND s.id=? AND d.user_id=? AND d.id=? AND d.id<>? AND d.revoked=0 AND d.role IN ('controller','workstation')`,
		a.space, a.user, r.PathValue("id"), a.device).Scan(&d.ID, &d.PublicKey, &d.Name)
	if err != nil {
		return err
	}
	return send(w, d)
}

func (h *Hub) grant(w http.ResponseWriter, r *http.Request, a principal) error {
	if a.device == "" || !a.role.Controls() {
		return denied
	}
	g := p.Grant{HubID: h.identity.ID, SpaceID: a.space, UserID: a.user, Expires: time.Now().Add(5 * time.Minute).Unix()}
	g.Controller.ID = a.device
	g.Host.ID = r.PathValue("id")
	err := h.rdb().QueryRow(`SELECT src.pub,dest.pub,s.policy,dest.draining FROM devices src JOIN devices dest USING(space_id) JOIN spaces s ON s.id=src.space_id WHERE src.space_id=? AND src.id=? AND src.token=? AND src.revoked=0 AND dest.id=? AND dest.revoked=0 AND dest.role IN ('workstation','executor')`, a.space, a.device, a.token, g.Host.ID).Scan(&g.Controller.PublicKey, &g.Host.PublicKey, &g.Policy, &g.Draining)
	if err != nil {
		return err
	}
	return send(w, map[string]string{"grant": p.IssueGrant(g, h.key)})
}
