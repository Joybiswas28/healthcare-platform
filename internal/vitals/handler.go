package vitals

import (
	"log/slog"
	"net/http"
	"strconv"

	"healthcare-platform/internal/auth"
	"healthcare-platform/internal/platform/httpx"
)

type Handler struct {
	store *Store
	log   *slog.Logger
}

func NewHandler(store *Store, log *slog.Logger) *Handler { return &Handler{store: store, log: log} }

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	httpx.WriteError(w, r, h.log, err)
}

func callerID(r *http.Request) string {
	p, _ := auth.FromContext(r.Context())
	return p.UserID
}

// GET /vitals?person=self|<member id>&kind=&days=
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days := 0
	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxDays {
			httpx.Error(w, http.StatusBadRequest, "days must be 1-730")
			return
		}
		days = n
	}
	rs, err := h.store.List(r.Context(), callerID(r), q.Get("person"), q.Get("kind"), days)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"readings": rs})
}

// POST /vitals
func (h *Handler) Add(w http.ResponseWriter, r *http.Request) {
	var in Input
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	rd, err := h.store.Add(r.Context(), callerID(r), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, rd)
}

// DELETE /vitals/{readingID}
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathUUID(r, "readingID")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.store.Delete(r.Context(), callerID(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) view(w http.ResponseWriter, r *http.Request, param string,
	get func(r *http.Request, userID, id string) (Shared, error)) {
	id, err := httpx.PathUUID(r, param)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := get(r, callerID(r), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// GET /appointments/{appointmentID}/vitals: for the patient or the doctor.
func (h *Handler) ForAppointment(w http.ResponseWriter, r *http.Request) {
	h.view(w, r, "appointmentID", func(r *http.Request, u, id string) (Shared, error) {
		return h.store.ForAppointment(r.Context(), u, id)
	})
}

// GET /consultations/{consultationID}/vitals
func (h *Handler) ForConsultation(w http.ResponseWriter, r *http.Request) {
	h.view(w, r, "consultationID", func(r *http.Request, u, id string) (Shared, error) {
		return h.store.ForConsultation(r.Context(), u, id)
	})
}

type shareInput struct {
	Shared bool `json:"shared"`
}

func (h *Handler) share(w http.ResponseWriter, r *http.Request, param string,
	set func(r *http.Request, ownerID, id string, on bool) (Shared, error)) {
	id, err := httpx.PathUUID(r, param)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in shareInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := set(r, callerID(r), id, in.Shared)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// PUT /appointments/{appointmentID}/vitals-share {"shared": true|false}
func (h *Handler) ShareWithAppointment(w http.ResponseWriter, r *http.Request) {
	h.share(w, r, "appointmentID", func(r *http.Request, o, id string, on bool) (Shared, error) {
		return h.store.ShareWithAppointment(r.Context(), o, id, on)
	})
}

// PUT /consultations/{consultationID}/vitals-share
func (h *Handler) ShareWithConsultation(w http.ResponseWriter, r *http.Request) {
	h.share(w, r, "consultationID", func(r *http.Request, o, id string, on bool) (Shared, error) {
		return h.store.ShareWithConsultation(r.Context(), o, id, on)
	})
}
