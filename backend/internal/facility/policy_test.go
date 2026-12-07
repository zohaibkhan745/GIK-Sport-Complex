package facility_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"giki-sports-backend/internal/facility"
	"giki-sports-backend/internal/user"
)

type customAlumniPolicy struct{}

func (customAlumniPolicy) Name() string { return "alumni" }
func (customAlumniPolicy) CanAccess(u *user.User, w *facility.TimeWindow) bool {
	return u != nil && u.Status == user.StatusActive && w != nil && w.Audience == "alumni"
}

func TestEligibilityPolicies_StrategiesAndClosurePrecedence(t *testing.T) {
	pktLoc := time.FixedZone("PKT", 5*3600)
	// Monday 2026-04-06 17:30 PKT
	mon1730 := time.Date(2026, 4, 6, 17, 30, 0, 0, pktLoc)

	student := &user.User{ID: uuid.New(), Email: "s@giki.edu.pk", Status: user.StatusActive, Roles: []user.Role{user.RoleStudent}}
	faculty := &user.User{ID: uuid.New(), Email: "f@giki.edu.pk", Status: user.StatusActive, Roles: []user.Role{user.RoleFaculty}}
	captain := &user.User{ID: uuid.New(), Email: "cap@giki.edu.pk", Status: user.StatusActive, Roles: []user.Role{user.RoleStudent}}
	director := &user.User{ID: uuid.New(), Email: "dir@giki.edu.pk", Status: user.StatusActive, Roles: []user.Role{user.RoleSportsDirector}}
	inactiveStudent := &user.User{ID: uuid.New(), Email: "off@giki.edu.pk", Status: user.StatusInactive, Roles: []user.Role{user.RoleStudent}}

	activeFac := &facility.Facility{
		ID:     uuid.New(),
		Slug:   "basketball-court",
		Status: facility.StatusActive,
		Schedules: []facility.Schedule{
			{ID: uuid.New(), DayOfWeek: 1, StartTime: "16:00:00", EndTime: "18:00:00", Audience: "student"},
		},
	}

	svc := facility.DefaultScheduleService()
	svc.RegisterPolicy(facility.NewTeamPolicy("basketball_boys", func(u *user.User, aud string) bool {
		return u.ID == captain.ID
	}))

	t.Run("StudentPolicy allows student on student and general windows only", func(t *testing.T) {
		p := facility.StudentPolicy{}
		if !p.CanAccess(student, &facility.TimeWindow{Audience: "student"}) {
			t.Error("expected student access to student window")
		}
		if !p.CanAccess(student, &facility.TimeWindow{Audience: "general"}) {
			t.Error("expected student access to general window")
		}
		if p.CanAccess(student, &facility.TimeWindow{Audience: "faculty"}) {
			t.Error("expected student denied from faculty window")
		}
		if p.CanAccess(inactiveStudent, &facility.TimeWindow{Audience: "general"}) {
			t.Error("expected inactive student denied")
		}
	})

	t.Run("FacultyPolicy allows faculty, staff, squash_faculty, general; denies student-only", func(t *testing.T) {
		p := facility.FacultyPolicy{}
		for _, aud := range []string{"faculty", "staff", "squash_faculty", "general"} {
			if !p.CanAccess(faculty, &facility.TimeWindow{Audience: aud}) {
				t.Errorf("expected faculty access to %q", aud)
			}
		}
		if p.CanAccess(faculty, &facility.TimeWindow{Audience: "student"}) {
			t.Error("expected faculty denied from student-only window")
		}
	})

	t.Run("TeamPolicy isolates varsity team windows to enrolled members", func(t *testing.T) {
		teamWin := &facility.TimeWindow{Audience: "basketball_boys"}
		if !svc.CanAccess(captain, activeFac, teamWin, mon1730) {
			t.Error("expected team captain to access basketball_boys window")
		}
		if svc.CanAccess(student, activeFac, teamWin, mon1730) {
			t.Error("expected non-member student denied from basketball_boys window")
		}
	})

	t.Run("mandatory facility closure rejects all users regardless of role or policy", func(t *testing.T) {
		until := mon1730.Add(2 * time.Hour)
		closedFac := &facility.Facility{
			ID:          uuid.New(),
			Slug:        "padel-court-1",
			Status:      facility.StatusMaintenance,
			StatusUntil: &until,
			Schedules: []facility.Schedule{
				{ID: uuid.New(), DayOfWeek: 1, StartTime: "16:00:00", EndTime: "18:00:00", Audience: "general"},
			},
		}
		for _, actor := range []*user.User{student, faculty, captain, director} {
			dec := svc.EvaluateFacilityAccessAt(actor, closedFac, mon1730)
			if dec.Allowed {
				t.Fatalf("expected closure to override policy and deny user %s", actor.Email)
			}
			if dec.FacilityStatus != facility.StatusMaintenance {
				t.Fatalf("expected FacilityStatus=maintenance, got %s", dec.FacilityStatus)
			}
		}
	})

	t.Run("elapsed statusUntil auto-reverts facility to active and evaluates schedules", func(t *testing.T) {
		expiredUntil := mon1730.Add(-10 * time.Minute)
		recoveredFac := &facility.Facility{
			ID:          uuid.New(),
			Slug:        "gymnasium",
			Status:      facility.StatusClosed,
			StatusUntil: &expiredUntil,
			Schedules: []facility.Schedule{
				{ID: uuid.New(), DayOfWeek: 1, StartTime: "17:00:00", EndTime: "19:00:00", Audience: "student"},
			},
		}
		decStudent := svc.EvaluateFacilityAccessAt(student, recoveredFac, mon1730)
		if !decStudent.Allowed || decStudent.MatchedPolicy != "student" {
			t.Fatalf("expected student allowed after closure expiry, got %+v", decStudent)
		}
		decFaculty := svc.EvaluateFacilityAccessAt(faculty, recoveredFac, mon1730)
		if decFaculty.Allowed {
			t.Fatalf("expected faculty denied during student window, got %+v", decFaculty)
		}
	})

	t.Run("Open-Closed extensibility: custom policy can be registered without modifying ScheduleService", func(t *testing.T) {
		extSvc := facility.DefaultScheduleService()
		extSvc.RegisterPolicy(customAlumniPolicy{})
		if !extSvc.CanAccess(student, activeFac, &facility.TimeWindow{Audience: "alumni"}, mon1730) {
			t.Error("expected dynamically registered policy to grant access")
		}
	})
}
