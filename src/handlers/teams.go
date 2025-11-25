package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"pr-reviewer/src/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

type TeamHandler struct {
	DB *pgxpool.Pool
}

func (h *TeamHandler) CreateTeam(w http.ResponseWriter, r *http.Request) {
	var req domain.Team
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	ctx := context.Background()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", "Database error", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback(ctx)

	// Check if team exists
	var exists bool
	err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM teams WHERE name = $1)", req.TeamName).Scan(&exists)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
		return
	}
	if exists {
		writeError(w, "TEAM_EXISTS", "team_name already exists", http.StatusBadRequest)
		return
	}

	// Create Team
	_, err = tx.Exec(ctx, "INSERT INTO teams (name) VALUES ($1)", req.TeamName)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
		return
	}

	// Create/Update Members
	for _, m := range req.Members {
		// Upsert user logic
		_, err = tx.Exec(ctx, `
			INSERT INTO users (id, username, is_active, team_name)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (id) DO UPDATE 
			SET username = EXCLUDED.username, is_active = EXCLUDED.is_active, team_name = EXCLUDED.team_name
		`, m.UserID, m.Username, m.IsActive, req.TeamName)

		if err != nil {
			writeError(w, "INTERNAL_ERROR", "Failed to add user "+m.UserID, http.StatusInternalServerError)
			return
		}
	}

	if err := tx.Commit(ctx); err != nil {
		writeError(w, "INTERNAL_ERROR", "Failed to commit transaction", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]interface{}{"team": req})
}

func (h *TeamHandler) GetTeam(w http.ResponseWriter, r *http.Request) {
	teamName := r.URL.Query().Get("team_name")
	if teamName == "" {
		writeError(w, "BAD_REQUEST", "team_name is required", http.StatusBadRequest)
		return
	}

	ctx := context.Background()

	var t domain.Team
	t.TeamName = teamName
	t.Members = []domain.TeamMember{}

	// Check team existence
	var exists bool
	err := h.DB.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM teams WHERE name = $1)", teamName).Scan(&exists)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
		return
	}
	if !exists {
		writeError(w, "NOT_FOUND", "Team not found", http.StatusNotFound)
		return
	}

	rows, err := h.DB.Query(ctx, "SELECT id, username, is_active FROM users WHERE team_name = $1", teamName)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var m domain.TeamMember
		if err := rows.Scan(&m.UserID, &m.Username, &m.IsActive); err != nil {
			continue
		}
		t.Members = append(t.Members, m)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(t)
}

func writeError(w http.ResponseWriter, code, message string, httpStatus int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(httpStatus)
	resp := domain.ErrorResponse{
		Error: domain.ErrorDetail{Code: code, Message: message},
	}
	json.NewEncoder(w).Encode(resp)
}