package facility

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"giki-sports-backend/internal/user"
)

var pktLocation = loadPKTLocation()

func loadPKTLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Karachi")
	if err == nil && loc != nil {
		return loc
	}
	return time.FixedZone("PKT", 5*3600)
}

// TimeWindow represents a recurring facility schedule window evaluated by EligibilityPolicy strategies.
type TimeWindow struct {
	ID         uuid.UUID
	FacilityID uuid.UUID
	DayOfWeek  int // ISO-8601 weekday: 1 (Monday) .. 7 (Sunday)
	StartTime  string
	EndTime    string
	Audience   string
}

// WindowFromSchedule adapts a persisted Schedule row into a policy TimeWindow.
func WindowFromSchedule(s Schedule) *TimeWindow {
	return &TimeWindow{
		ID:         s.ID,
		FacilityID: s.FacilityID,
		DayOfWeek:  s.DayOfWeek,
		StartTime:  s.StartTime,
		EndTime:    s.EndTime,
		Audience:   strings.TrimSpace(strings.ToLower(s.Audience)),
	}
}

// ContainsPKT checks whether dayOfWeek (1..7) and wallClockSec [0, 86400) fall inside [StartTime, EndTime).
func (w *TimeWindow) ContainsPKT(dayOfWeek, wallClockSec int) bool {
	if w == nil || w.DayOfWeek != dayOfWeek {
		return false
	}
	startSec, err := ParseWallClockSeconds(w.StartTime, false)
	if err != nil {
		return false
	}
	endSec, err := ParseWallClockSeconds(w.EndTime, true)
	if err != nil {
		return false
	}
	return wallClockSec >= startSec && wallClockSec < endSec
}

// EligibilityPolicy defines the behavioral Strategy interface (SE-423 §6.2, FR-02)
// determining whether a user qualifies to access a specific schedule TimeWindow.
type EligibilityPolicy interface {
	Name() string
	CanAccess(u *user.User, window *TimeWindow) bool
}

// GeneralPolicy permits any active university user during "general" campus open windows.
type GeneralPolicy struct{}

// Name returns the strategy identifier.
func (GeneralPolicy) Name() string { return "general" }

// CanAccess returns true when the user account is active and the window audience is "general".
func (GeneralPolicy) CanAccess(u *user.User, window *TimeWindow) bool {
	return isActiveUserWithValidWindow(u, window) && strings.EqualFold(window.Audience, "general")
}

// StudentPolicy permits active student users during "student" or "general" windows.
type StudentPolicy struct{}

// Name returns the strategy identifier.
func (StudentPolicy) Name() string { return "student" }

// CanAccess grants access when an active user holds user.RoleStudent and the window targets "student" or "general".
func (StudentPolicy) CanAccess(u *user.User, window *TimeWindow) bool {
	if !isActiveUserWithValidWindow(u, window) || !userHasRole(u, user.RoleStudent) {
		return false
	}
	aud := strings.ToLower(strings.TrimSpace(window.Audience))
	return aud == "student" || aud == "general"
}

// FacultyPolicy permits active faculty users during "faculty", "staff", "squash_faculty", or "general" windows.
type FacultyPolicy struct{}

// Name returns the strategy identifier.
func (FacultyPolicy) Name() string { return "faculty" }

// CanAccess grants access when an active user holds user.RoleFaculty for faculty-eligible windows.
func (FacultyPolicy) CanAccess(u *user.User, window *TimeWindow) bool {
	if !isActiveUserWithValidWindow(u, window) || !userHasRole(u, user.RoleFaculty) {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(window.Audience)) {
	case "faculty", "staff", "squash_faculty", "general":
		return true
	default:
		return false
	}
}

// StaffPolicy permits active staff/administrative accounts (faculty, cashier, director, super_admin) on "staff" or "general" windows.
type StaffPolicy struct{}

// Name returns the strategy identifier.
func (StaffPolicy) Name() string { return "staff" }

// CanAccess grants access when an active user holds a staff-eligible role during "staff" or "general" windows.
func (StaffPolicy) CanAccess(u *user.User, window *TimeWindow) bool {
	if !isActiveUserWithValidWindow(u, window) {
		return false
	}
	if !userHasAnyRole(u, user.RoleFaculty, user.RoleCashier, user.RoleSportsDirector, user.RoleSuperAdmin) {
		return false
	}
	aud := strings.ToLower(strings.TrimSpace(window.Audience))
	return aud == "staff" || aud == "general"
}

// TeamPolicy grants access to dedicated team/cohort windows based on membership evaluation.
type TeamPolicy struct {
	policyName   string
	teamAudience string
	isMember     func(u *user.User, audience string) bool
}

// NewTeamPolicy constructs a TeamPolicy strategy for a team/cohort audience (e.g. "cricket_team", "women_only").
func NewTeamPolicy(teamAudience string, isMember func(u *user.User, audience string) bool) TeamPolicy {
	normalized := strings.ToLower(strings.TrimSpace(teamAudience))
	return TeamPolicy{
		policyName:   "team:" + normalized,
		teamAudience: normalized,
		isMember:     isMember,
	}
}

// Name returns the strategy identifier.
func (p TeamPolicy) Name() string {
	if p.policyName != "" {
		return p.policyName
	}
	return "team"
}

// CanAccess verifies an active user belongs to the target team cohort or the window is general.
func (p TeamPolicy) CanAccess(u *user.User, window *TimeWindow) bool {
	if !isActiveUserWithValidWindow(u, window) {
		return false
	}
	aud := strings.ToLower(strings.TrimSpace(window.Audience))
	if aud == "general" {
		return true
	}
	if p.teamAudience != "" && aud != p.teamAudience {
		return false
	}
	if p.isMember == nil {
		return false
	}
	return p.isMember(u, aud)
}

// DirectorPolicy grants operational supervisory access across active windows for sports_director and super_admin.
// Mandatory facility closures checked by ScheduleService still supersede this strategy.
type DirectorPolicy struct{}

// Name returns the strategy identifier.
func (DirectorPolicy) Name() string { return "director" }

// CanAccess grants supervisory access when the facility window is operational and user holds an admin role.
func (DirectorPolicy) CanAccess(u *user.User, window *TimeWindow) bool {
	if !isActiveUserWithValidWindow(u, window) {
		return false
	}
	return userHasAnyRole(u, user.RoleSportsDirector, user.RoleSuperAdmin)
}

// AccessDecision explains the outcome of a ScheduleService eligibility evaluation.
type AccessDecision struct {
	Allowed         bool
	FacilityStatus  OperationalStatus
	MatchedPolicy   string
	MatchedWindowID *uuid.UUID
	MatchedAudience string
	Reason          string
	MatchingWindows []Schedule
}

// ScheduleService enforces mandatory facility operational closures first and then delegates
// access evaluation to registered EligibilityPolicy strategies (Open-Closed Principle).
type ScheduleService struct {
	policies []EligibilityPolicy
}

// NewScheduleService builds a ScheduleService with the supplied ordered EligibilityPolicy strategies.
func NewScheduleService(policies ...EligibilityPolicy) *ScheduleService {
	copied := make([]EligibilityPolicy, 0, len(policies))
	for _, p := range policies {
		if p != nil {
			copied = append(copied, p)
		}
	}
	return &ScheduleService{policies: copied}
}

// DefaultScheduleService returns a ScheduleService pre-registered with standard campus eligibility policies.
func DefaultScheduleService() *ScheduleService {
	return NewScheduleService(
		GeneralPolicy{},
		StudentPolicy{},
		FacultyPolicy{},
		StaffPolicy{},
		DirectorPolicy{},
	)
}

// RegisterPolicy appends a new EligibilityPolicy strategy without modifying core evaluation logic (OCP).
func (s *ScheduleService) RegisterPolicy(policy EligibilityPolicy) {
	if policy == nil {
		return
	}
	s.policies = append(s.policies, policy)
}

// CanAccess returns whether u is permitted to access window at fac at timestamp now.
func (s *ScheduleService) CanAccess(u *user.User, fac *Facility, window *TimeWindow, now time.Time) bool {
	return s.EvaluateWindowAccess(u, fac, window, now).Allowed
}

// EvaluateWindowAccess checks mandatory operational status FIRST, then evaluates registered EligibilityPolicy strategies.
func (s *ScheduleService) EvaluateWindowAccess(u *user.User, fac *Facility, window *TimeWindow, now time.Time) AccessDecision {
	if fac == nil {
		return AccessDecision{Allowed: false, Reason: "facility not found"}
	}

	effStatus := fac.EffectiveStatusAt(now)
	if effStatus != StatusActive {
		return AccessDecision{
			Allowed:        false,
			FacilityStatus: effStatus,
			Reason:         fmt.Sprintf("facility is unavailable due to %s status", effStatus),
		}
	}

	if u == nil || u.Status != user.StatusActive {
		return AccessDecision{
			Allowed:        false,
			FacilityStatus: effStatus,
			Reason:         "user account is inactive or unauthenticated",
		}
	}
	if window == nil {
		return AccessDecision{
			Allowed:        false,
			FacilityStatus: effStatus,
			Reason:         "no active schedule window selected",
		}
	}

	for _, policy := range s.policies {
		if policy.CanAccess(u, window) {
			winID := window.ID
			return AccessDecision{
				Allowed:         true,
				FacilityStatus:  effStatus,
				MatchedPolicy:   policy.Name(),
				MatchedWindowID: &winID,
				MatchedAudience: window.Audience,
				Reason:          fmt.Sprintf("access granted by %s policy for %s window", policy.Name(), window.Audience),
			}
		}
	}

	return AccessDecision{
		Allowed:         false,
		FacilityStatus:  effStatus,
		MatchedAudience: window.Audience,
		Reason:          fmt.Sprintf("user is not eligible for %q schedule window", window.Audience),
	}
}

// EvaluateFacilityAccessAt checks mandatory facility closure first and evaluates all schedule windows active at ts.
func (s *ScheduleService) EvaluateFacilityAccessAt(u *user.User, fac *Facility, ts time.Time) AccessDecision {
	if fac == nil {
		return AccessDecision{Allowed: false, Reason: "facility not found"}
	}

	effStatus := fac.EffectiveStatusAt(ts)
	if effStatus != StatusActive {
		return AccessDecision{
			Allowed:         false,
			FacilityStatus:  effStatus,
			Reason:          fmt.Sprintf("facility is unavailable due to %s status", effStatus),
			MatchingWindows: make([]Schedule, 0),
		}
	}

	if u == nil || u.Status != user.StatusActive {
		return AccessDecision{
			Allowed:         false,
			FacilityStatus:  effStatus,
			Reason:          "user account is inactive or unauthenticated",
			MatchingWindows: make([]Schedule, 0),
		}
	}

	pktTime := ts.In(pktLocation)
	isoDay := isoWeekday(pktTime.Weekday())
	wallSec := pktTime.Hour()*3600 + pktTime.Minute()*60 + pktTime.Second()

	matching := make([]Schedule, 0)
	for _, sched := range fac.Schedules {
		if WindowFromSchedule(sched).ContainsPKT(isoDay, wallSec) {
			matching = append(matching, sched)
		}
	}

	if len(matching) == 0 {
		return AccessDecision{
			Allowed:         false,
			FacilityStatus:  effStatus,
			Reason:          "no recurring schedule window is active at the requested PKT time",
			MatchingWindows: matching,
		}
	}

	for _, sched := range matching {
		decision := s.EvaluateWindowAccess(u, fac, WindowFromSchedule(sched), ts)
		if decision.Allowed {
			decision.MatchingWindows = matching
			return decision
		}
	}

	return AccessDecision{
		Allowed:         false,
		FacilityStatus:  effStatus,
		MatchedAudience: matching[0].Audience,
		Reason:          fmt.Sprintf("user is not eligible for active %q schedule window", matching[0].Audience),
		MatchingWindows: matching,
	}
}

func isActiveUserWithValidWindow(u *user.User, window *TimeWindow) bool {
	return u != nil && u.Status == user.StatusActive && window != nil && strings.TrimSpace(window.Audience) != ""
}

func userHasRole(u *user.User, role user.Role) bool {
	for _, r := range u.Roles {
		if r == role {
			return true
		}
	}
	return false
}

func userHasAnyRole(u *user.User, allowed ...user.Role) bool {
	for _, r := range allowed {
		if userHasRole(u, r) {
			return true
		}
	}
	return false
}

func isoWeekday(wd time.Weekday) int {
	if wd == time.Sunday {
		return 7
	}
	return int(wd)
}
