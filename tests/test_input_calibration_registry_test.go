package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch58-go-game-other-02"
)

func newRegistry() *impl.InputCalibrationRegistry {
	return impl.NewInputCalibrationRegistry(impl.CalibrationConfig{MaxProfiles: 5, MaxDevices: 3})
}

func radialProfile(id string) impl.CalibrationProfile {
	return impl.CalibrationProfile{ID: id, Deadzone: 0.2, OuterThreshold: 1, CurveExponent: 1, Mode: impl.ModeRadial}
}

func axialProfile(id string) impl.CalibrationProfile {
	return impl.CalibrationProfile{ID: id, Deadzone: 0.1, OuterThreshold: 1, CurveExponent: 1, Mode: impl.ModeAxial}
}

func tightProfile(id string) impl.CalibrationProfile {
	return impl.CalibrationProfile{ID: id, Deadzone: 0.4, OuterThreshold: 1, CurveExponent: 1, Mode: impl.ModeRadial}
}

func putProfile(t *testing.T, r *impl.InputCalibrationRegistry, profile impl.CalibrationProfile) {
	t.Helper()
	if err := r.PutProfile(profile); err != nil {
		t.Fatalf("PutProfile(%q) failed: %v", profile.ID, err)
	}
}

func bindDevice(t *testing.T, r *impl.InputCalibrationRegistry, deviceID, profileID string) impl.DeviceBinding {
	t.Helper()
	binding, err := r.BindDevice(deviceID, profileID)
	if err != nil {
		t.Fatalf("BindDevice(%q, %q) failed: %v", deviceID, profileID, err)
	}
	return binding
}

func applyVector(t *testing.T, r *impl.InputCalibrationRegistry, deviceID string, raw impl.InputVector) impl.InputVector {
	t.Helper()
	out, err := r.Apply(deviceID, raw)
	if err != nil {
		t.Fatalf("Apply(%q, %+v) failed: %v", deviceID, raw, err)
	}
	return out
}

func near(got, want float64) bool {
	return math.Abs(got-want) <= 1e-6
}

func TestPutProfileValidatesFields(t *testing.T) {
	cases := []impl.CalibrationProfile{
		{ID: "", Deadzone: 0.2, OuterThreshold: 1, CurveExponent: 1, Mode: impl.ModeRadial},
		{ID: "neg", Deadzone: -0.1, OuterThreshold: 1, CurveExponent: 1, Mode: impl.ModeRadial},
		{ID: "cross", Deadzone: 0.8, OuterThreshold: 0.5, CurveExponent: 1, Mode: impl.ModeRadial},
		{ID: "outer", Deadzone: 0.2, OuterThreshold: 1.2, CurveExponent: 1, Mode: impl.ModeRadial},
		{ID: "curve", Deadzone: 0.2, OuterThreshold: 1, CurveExponent: 0, Mode: impl.ModeRadial},
		{ID: "mode", Deadzone: 0.2, OuterThreshold: 1, CurveExponent: 1, Mode: "square"},
	}
	for _, profile := range cases {
		r := newRegistry()
		if err := r.PutProfile(profile); !errors.Is(err, impl.ErrInvalidProfile) {
			t.Fatalf("PutProfile(%+v) error = %v, want ErrInvalidProfile", profile, err)
		}
	}
}

func TestPutProfileEnforcesLimit(t *testing.T) {
	r := impl.NewInputCalibrationRegistry(impl.CalibrationConfig{MaxProfiles: 2, MaxDevices: 2})
	putProfile(t, r, radialProfile("one"))
	putProfile(t, r, axialProfile("two"))
	if err := r.PutProfile(tightProfile("three")); !errors.Is(err, impl.ErrProfileLimit) {
		t.Fatalf("over profile limit error = %v, want ErrProfileLimit", err)
	}
	updated := radialProfile("one")
	updated.CurveExponent = 2
	if err := r.PutProfile(updated); err != nil {
		t.Fatalf("updating existing profile failed: %v", err)
	}
}

func TestSetDefaultProfileRequiresKnownProfile(t *testing.T) {
	r := newRegistry()
	if err := r.SetDefaultProfile("missing"); !errors.Is(err, impl.ErrProfileNotFound) {
		t.Fatalf("unknown default error = %v, want ErrProfileNotFound", err)
	}
	putProfile(t, r, radialProfile("radial"))
	if err := r.SetDefaultProfile("radial"); err != nil {
		t.Fatalf("SetDefaultProfile failed: %v", err)
	}
}

func TestBindDeviceRequiresKnownProfile(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	if _, err := r.BindDevice(" ", "radial"); !errors.Is(err, impl.ErrInvalidDevice) {
		t.Fatalf("blank device error = %v, want ErrInvalidDevice", err)
	}
	if _, err := r.BindDevice("pad-1", "missing"); !errors.Is(err, impl.ErrProfileNotFound) {
		t.Fatalf("unknown profile error = %v, want ErrProfileNotFound", err)
	}
}

func TestUnknownDeviceUsesDefaultProfile(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	if err := r.SetDefaultProfile("radial"); err != nil {
		t.Fatalf("SetDefaultProfile failed: %v", err)
	}
	center := applyVector(t, r, "pad-unknown", impl.InputVector{X: 0.6, Y: 0})
	if !near(center.X, 0.5) || !near(center.Y, 0) {
		t.Fatalf("calibrated vector = %+v, want 0.5,0", center)
	}
	dead := applyVector(t, r, "pad-unknown", impl.InputVector{X: 0.1, Y: 0})
	if !near(dead.X, 0) || !near(dead.Y, 0) {
		t.Fatalf("deadzone vector = %+v, want 0,0", dead)
	}
}

func TestUnknownDeviceWithoutDefaultRejected(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	if _, err := r.Apply("pad-unknown", impl.InputVector{X: 0.6}); !errors.Is(err, impl.ErrNoDefaultProfile) {
		t.Fatalf("missing default error = %v, want ErrNoDefaultProfile", err)
	}
	if _, ok := r.ProfileFor("pad-unknown"); ok {
		t.Fatal("ProfileFor unknown = true, want false")
	}
}

func TestBindDeviceEnforcesDeviceLimit(t *testing.T) {
	r := impl.NewInputCalibrationRegistry(impl.CalibrationConfig{MaxProfiles: 3, MaxDevices: 1})
	putProfile(t, r, radialProfile("radial"))
	putProfile(t, r, axialProfile("axial"))
	bindDevice(t, r, "pad-1", "radial")
	if _, err := r.BindDevice("pad-2", "axial"); !errors.Is(err, impl.ErrDeviceLimit) {
		t.Fatalf("over device limit error = %v, want ErrDeviceLimit", err)
	}
	if _, err := r.BindDevice("pad-1", "radial"); err != nil {
		t.Fatalf("idempotent bind failed: %v", err)
	}
	if !r.UnbindDevice("pad-1") {
		t.Fatal("UnbindDevice(pad-1) = false, want true")
	}
	bindDevice(t, r, "pad-2", "axial")
}

func TestBoundDeviceOverridesDefault(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	putProfile(t, r, axialProfile("axial"))
	if err := r.SetDefaultProfile("radial"); err != nil {
		t.Fatalf("SetDefaultProfile failed: %v", err)
	}
	bindDevice(t, r, "pad-1", "axial")
	out := applyVector(t, r, "pad-1", impl.InputVector{X: 0.6, Y: -0.05})
	if !near(out.X, 5.0/9.0) || !near(out.Y, 0) {
		t.Fatalf("bound axial output = %+v, want 0.555555,0", out)
	}
	profile, ok := r.ProfileFor("pad-1")
	if !ok || profile.ID != "axial" {
		t.Fatalf("ProfileFor(pad-1) = %+v, %v; want axial", profile, ok)
	}
}

func TestStageRequiresBoundDevice(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	putProfile(t, r, tightProfile("tight"))
	if _, err := r.StageDeviceProfile("pad-1", "tight", 10); !errors.Is(err, impl.ErrDeviceNotFound) {
		t.Fatalf("stage unbound device error = %v, want ErrDeviceNotFound", err)
	}
	bindDevice(t, r, "pad-1", "radial")
	if _, err := r.StageDeviceProfile("pad-1", "missing", 10); !errors.Is(err, impl.ErrProfileNotFound) {
		t.Fatalf("stage unknown profile error = %v, want ErrProfileNotFound", err)
	}
}

func TestStagedChangeAppliesOnlyAfterCommit(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	putProfile(t, r, axialProfile("axial"))
	putProfile(t, r, tightProfile("tight"))
	if err := r.SetDefaultProfile("radial"); err != nil {
		t.Fatalf("SetDefaultProfile failed: %v", err)
	}
	bindDevice(t, r, "pad-1", "axial")
	pending, err := r.StageDeviceProfile("pad-1", "tight", 10)
	if err != nil {
		t.Fatalf("StageDeviceProfile failed: %v", err)
	}
	if pending.Revision != 2 || pending.StageTick != 10 {
		t.Fatalf("pending = %+v, want revision 2 at tick 10", pending)
	}
	before := applyVector(t, r, "pad-1", impl.InputVector{X: 0.6})
	if !near(before.X, 5.0/9.0) {
		t.Fatalf("output before commit = %+v, want axial 0.555555", before)
	}
	if _, err := r.CommitPending("pad-1", 10); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("commit at stage tick error = %v, want ErrTickOrder", err)
	}
	afterReject := applyVector(t, r, "pad-1", impl.InputVector{X: 0.6})
	if !near(afterReject.X, 5.0/9.0) {
		t.Fatalf("output after rejected commit = %+v, want axial 0.555555", afterReject)
	}
	binding, err := r.CommitPending("pad-1", 11)
	if err != nil {
		t.Fatalf("CommitPending failed: %v", err)
	}
	if binding.ProfileID != "tight" || binding.Revision != 2 {
		t.Fatalf("binding after commit = %+v, want tight revision 2", binding)
	}
	after := applyVector(t, r, "pad-1", impl.InputVector{X: 0.6})
	if !near(after.X, 1.0/3.0) {
		t.Fatalf("output after commit = %+v, want 0.333333", after)
	}
	profile, ok := r.ProfileFor("pad-1")
	if !ok || profile.ID != "tight" {
		t.Fatalf("ProfileFor after commit = %+v, %v; want tight", profile, ok)
	}
}

func TestCommitWithoutPendingRejected(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	bindDevice(t, r, "pad-1", "radial")
	if _, err := r.CommitPending("pad-1", 1); !errors.Is(err, impl.ErrNoPending) {
		t.Fatalf("commit without pending error = %v, want ErrNoPending", err)
	}
}

func TestDiscardPendingKeepsActiveProfile(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	putProfile(t, r, axialProfile("axial"))
	putProfile(t, r, tightProfile("tight"))
	bindDevice(t, r, "pad-1", "axial")
	if _, err := r.StageDeviceProfile("pad-1", "tight", 5); err != nil {
		t.Fatalf("StageDeviceProfile failed: %v", err)
	}
	if !r.DiscardPending("pad-1") {
		t.Fatal("DiscardPending = false, want true")
	}
	if r.DiscardPending("pad-1") {
		t.Fatal("second DiscardPending = true, want false")
	}
	out := applyVector(t, r, "pad-1", impl.InputVector{X: 0.6})
	if !near(out.X, 5.0/9.0) {
		t.Fatalf("output after discard = %+v, want axial 0.555555", out)
	}
}

func TestUnbindDeviceFallsBackToDefault(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	putProfile(t, r, axialProfile("axial"))
	if err := r.SetDefaultProfile("radial"); err != nil {
		t.Fatalf("SetDefaultProfile failed: %v", err)
	}
	bindDevice(t, r, "pad-1", "axial")
	if !r.UnbindDevice("pad-1") {
		t.Fatal("UnbindDevice = false, want true")
	}
	if r.UnbindDevice("pad-1") {
		t.Fatal("second UnbindDevice = true, want false")
	}
	out := applyVector(t, r, "pad-1", impl.InputVector{X: 0.6})
	if !near(out.X, 0.5) {
		t.Fatalf("output after unbind = %+v, want radial 0.5", out)
	}
}

func TestSnapshotRestorePreservesBindingsAndPending(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	putProfile(t, r, axialProfile("axial"))
	putProfile(t, r, tightProfile("tight"))
	if err := r.SetDefaultProfile("radial"); err != nil {
		t.Fatalf("SetDefaultProfile failed: %v", err)
	}
	bindDevice(t, r, "pad-1", "axial")
	if _, err := r.StageDeviceProfile("pad-1", "tight", 5); err != nil {
		t.Fatalf("StageDeviceProfile failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRegistry()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stats := restored.Stats()
	if stats.Profiles != 3 || stats.Devices != 1 || stats.DefaultProfile != "radial" || stats.Pending != 1 {
		t.Fatalf("restored stats = %+v, want 3 profiles, 1 device, radial default, 1 pending", stats)
	}
	before := applyVector(t, restored, "pad-1", impl.InputVector{X: 0.6})
	if !near(before.X, 5.0/9.0) {
		t.Fatalf("restored output before commit = %+v, want axial 0.555555", before)
	}
	binding, err := restored.CommitPending("pad-1", 6)
	if err != nil {
		t.Fatalf("CommitPending after restore failed: %v", err)
	}
	if binding.ProfileID != "tight" || binding.Revision != 2 {
		t.Fatalf("binding after restored commit = %+v, want tight revision 2", binding)
	}
	after := applyVector(t, restored, "pad-1", impl.InputVector{X: 0.6})
	if !near(after.X, 1.0/3.0) {
		t.Fatalf("restored output after commit = %+v, want 0.333333", after)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newRegistry()
	putProfile(t, r, radialProfile("radial"))
	if err := r.SetDefaultProfile("radial"); err != nil {
		t.Fatalf("SetDefaultProfile failed: %v", err)
	}
	bindDevice(t, r, "pad-1", "radial")
	if err := r.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	stats := r.Stats()
	if stats.Devices != 1 || stats.DefaultProfile != "radial" {
		t.Fatalf("stats after bad restore = %+v, want preserved binding and default", stats)
	}
	profile, ok := r.ProfileFor("pad-1")
	if !ok || profile.ID != "radial" {
		t.Fatalf("ProfileFor after bad restore = %+v, %v; want radial", profile, ok)
	}
}
