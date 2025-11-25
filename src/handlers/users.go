package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"pr-reviewer/src/domain"

	"github.com/jackc/pgx/v5/pgxpool"
)

type UserHandler struct {
	DB *pgxpool.Pool
}

func (h *UserHandler) SetIsActive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID   string `json:"user_id"`
		IsActive bool   `json:"is_active"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid body", http.StatusBadRequest)
		return
	}

	ctx := context.Background()
	var user domain.User
	
	err := h.DB.QueryRow(ctx, `
		UPDATE users SET is_active = $1 WHERE id = $2 
		RETURNING id, username, team_name, is_active`,
		req.IsActive, req.UserID,
	).Scan(&user.UserID, &user.Username, &user.TeamName, &user.IsActive)

	if err != nil {
		writeError(w, "NOT_FOUND", "User not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"user": user})
}

func (h *UserHandler) GetReview(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("user_id")
	if userID == "" {
		writeError(w, "BAD_REQUEST", "user_id is required", http.StatusBadRequest)
		return
	}

	ctx := context.Background()
	
	// Check if user exists just for sanity (optional but polite)
	var exists bool
	h.DB.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=$1)", userID).Scan(&exists)
	// We proceed even if false, just returning empty list as per typical REST patterns, 
	// or return 404 if strict. Assuming empty list if user valid or invalid contextually less critical here.
	
	rows, err := h.DB.Query(ctx, `
		SELECT pr.id, pr.name, pr.author_id, pr.status 
		FROM pull_requests pr
		JOIN pr_reviewers rev ON pr.id = rev.pr_id
		WHERE rev.reviewer_id = $1
	`, userID)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	prs := []domain.PullRequestShort{}
	for rows.Next() {
		var pr domain.PullRequestShort
		if err := rows.Scan(&pr.ID, &pr.Name, &pr.AuthorID, &pr.Status); err == nil {
			prs = append(prs, pr)
		}
	}

	response := map[string]interface{}{
		"user_id":       userID,
		"pull_requests": prs,
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}