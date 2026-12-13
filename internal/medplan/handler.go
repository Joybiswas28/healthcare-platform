package medplan

import (
	"log/slog"
	"net/http"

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

// GET /prescriptions/{prescriptionID}/medicine-plan: the running plan, if any,
// and a draft read from the prescription.
func (h *Handler) ForPrescription(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathUUID(r, "prescriptionID")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	draft, err := h.store.Draft(r.Context(), callerID(r), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	plan, err := h.store.ForPrescription(r.Context(), callerID(r), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"plan": plan, "draft": draft})
}

// PUT /prescriptions/{prescriptionID}/medicine-plan
func (h *Handler) Save(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathUUID(r, "prescriptionID")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in Input
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	p, err := h.store.Save(r.Context(), callerID(r), id, in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, p)
}

// GET /medicine-plans
func (h *Handler) Running(w http.ResponseWriter, r *http.Request) {
	ps, err := h.store.Running(r.Context(), callerID(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"plans": ps})
}

type doseInput struct {
	Index int    `json:"index"`
	Date  string `json:"date"`
	Slot  string `json:"slot"`
	Taken bool   `json:"taken"`
}

// POST /medicine-plans/{planID}/doses
func (h *Handler) MarkDose(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathUUID(r, "planID")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var in doseInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	p, err := h.store.MarkDose(r.Context(), callerID(r), id, in.Index, in.Date, in.Slot, in.Taken)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, p)
}

// DELETE /medicine-plans/{planID}
func (h *Handler) Stop(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathUUID(r, "planID")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.store.Stop(r.Context(), callerID(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
