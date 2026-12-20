package dashboard

import (
	"net/http"
	"os"
	"time"

	"github.com/degoke/geass/pkg/frontdoor"
)

// behindFrontDoor is whether the console serves this dashboard. The management server then sets its address.
func (s *Server) behindFrontDoor() bool {
	return s.frontDoorKey != "" || os.Getenv(frontdoor.EnvKey) != ""
}

// frontDoorSession is the session of a request that came through the console, or nil when it carries no front door
// token. ok is false when it carries one that is not valid.
func (s *Server) frontDoorSession(r *http.Request) (session *dashboardSessionInfo, ok bool) {
	token := r.Header.Get(frontdoor.Header)
	if token == "" {
		return nil, true
	}
	key, org := s.frontDoorKey, s.frontDoorOrg
	if key == "" {
		key, org = os.Getenv(frontdoor.EnvKey), os.Getenv(envAuthOrganization)
	}
	now := time.Now
	if s.frontDoorNow != nil {
		now = s.frontDoorNow
	}
	claims, err := frontdoor.Verify(key, org, token, now())
	if err != nil {
		return nil, false
	}
	role := dashboardRoleViewer
	if claims.Role == "owner" || claims.Role == "admin" {
		role = dashboardRoleAdmin
	}
	return &dashboardSessionInfo{
		Username: claims.Email, Role: role, CanMutate: role == dashboardRoleAdmin, CanReadSensitive: role == dashboardRoleAdmin,
		Identity: "geass-auth:" + claims.UserID,
	}, true
}
