package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"pr-reviewer/src/domain"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PRHandler struct {
	DB *pgxpool.Pool
}

// CreatePR assigns up to 2 reviewers from author's team
func (h *PRHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string `json:"pull_request_id"`
		Name     string `json:"pull_request_name"`
		AuthorID string `json:"author_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid body", http.StatusBadRequest)
		return
	}

	ctx := context.Background()

	// 1. Validate Author and Get Team
	var teamName string
	err := h.DB.QueryRow(ctx, "SELECT team_name FROM users WHERE id = $1", req.AuthorID).Scan(&teamName)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeError(w, "NOT_FOUND", "Author not found", http.StatusNotFound)
		} else {
			writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
		}
		return
	}

	// 2. Check duplicate PR
	var exists bool
	h.DB.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pull_requests WHERE id=$1)", req.ID).Scan(&exists)
	if exists {
		writeError(w, "PR_EXISTS", "PR id already exists", http.StatusConflict)
		return
	}

	// 3. Select Reviewers (Active, Same Team, Not Author)
	// Random selection done via SQL for simplicity
	rows, err := h.DB.Query(ctx, `
		SELECT id FROM users 
		WHERE team_name = $1 AND is_active = true AND id != $2 
		ORDER BY RANDOM() LIMIT 2
	`, teamName, req.AuthorID)
	
	if err != nil {
		writeError(w, "INTERNAL_ERROR", "Failed to select reviewers", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	var reviewers []string
	for rows.Next() {
		var rID string
		rows.Scan(&rID)
		reviewers = append(reviewers, rID)
	}

	// 4. Transaction insert
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", "DB Error", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		INSERT INTO pull_requests (id, name, author_id, status) VALUES ($1, $2, $3, 'OPEN')
	`, req.ID, req.Name, req.AuthorID)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
		return
	}

	for _, revID := range reviewers {
		_, err := tx.Exec(ctx, "INSERT INTO pr_reviewers (pr_id, reviewer_id) VALUES ($1, $2)", req.ID, revID)
		if err != nil {
			writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
			return
		}
	}

	if err := tx.Commit(ctx); err != nil {
		writeError(w, "INTERNAL_ERROR", "Commit failed", http.StatusInternalServerError)
		return
	}

	resp := domain.PullRequest{
		ID:                req.ID,
		Name:              req.Name,
		AuthorID:          req.AuthorID,
		Status:            "OPEN",
		AssignedReviewers: reviewers,
	}
	
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]interface{}{"pr": resp})
}

func (h *PRHandler) Merge(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"pull_request_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid body", http.StatusBadRequest)
		return
	}

	ctx := context.Background()
	
	// Idempotent update
	// We update status and merged_at only if it's currently OPEN. 
	// If it is already MERGED, we do nothing to data but return current state.
	
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", "DB Error", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback(ctx)

	var pr domain.PullRequest
	var mergedAtTime time.Time

	// Get current state
	err = tx.QueryRow(ctx, `
		SELECT id, name, author_id, status, COALESCE(merged_at, NOW()) 
		FROM pull_requests WHERE id = $1 FOR UPDATE`, req.ID).
		Scan(&pr.ID, &pr.Name, &pr.AuthorID, &pr.Status, &mergedAtTime)

	if err == pgx.ErrNoRows {
		writeError(w, "NOT_FOUND", "PR not found", http.StatusNotFound)
		return
	} else if err != nil {
		writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
		return
	}

	if pr.Status == "OPEN" {
		now := time.Now()
		_, err = tx.Exec(ctx, "UPDATE pull_requests SET status='MERGED', merged_at=$1 WHERE id=$2", now, req.ID)
		if err != nil {
			writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
			return
		}
		pr.Status = "MERGED"
		pr.MergedAt = &now
	} else {
		// Already merged
		pr.MergedAt = &mergedAtTime
	}

	// Fetch reviewers
	revRows, _ := tx.Query(ctx, "SELECT reviewer_id FROM pr_reviewers WHERE pr_id=$1", req.ID)
	defer revRows.Close()
	pr.AssignedReviewers = []string{}
	for revRows.Next() {
		var rID string
		revRows.Scan(&rID)
		pr.AssignedReviewers = append(pr.AssignedReviewers, rID)
	}

	tx.Commit(ctx)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"pr": pr})
}

func (h *PRHandler) Reassign(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID        string `json:"pull_request_id"`
		OldUserID string `json:"old_user_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid body", http.StatusBadRequest)
		return
	}

	ctx := context.Background()
	tx, err := h.DB.Begin(ctx)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", "DB Error", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback(ctx)

	// 1. Get PR status and details
	var prStatus, authorID string
	err = tx.QueryRow(ctx, "SELECT status, author_id FROM pull_requests WHERE id = $1 FOR UPDATE", req.ID).Scan(&prStatus, &authorID)
	if err == pgx.ErrNoRows {
		writeError(w, "NOT_FOUND", "PR not found", http.StatusNotFound)
		return
	}
	if prStatus == "MERGED" {
		writeError(w, "PR_MERGED", "cannot reassign on merged PR", http.StatusConflict)
		return
	}

	// 2. Verify Old Reviewer is assigned
	var isAssigned bool
	tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pr_reviewers WHERE pr_id=$1 AND reviewer_id=$2)", req.ID, req.OldUserID).Scan(&isAssigned)
	if !isAssigned {
		writeError(w, "NOT_ASSIGNED", "reviewer is not assigned to this PR", http.StatusConflict)
		return
	}

	// 3. Find replacement
	// Requirements: Active, Same Team as Old Reviewer, Not Author, Not Already Reviewing THIS PR
	var newReviewerID string
	err = tx.QueryRow(ctx, `
		SELECT u.id 
		FROM users u
		WHERE u.team_name = (SELECT team_name FROM users WHERE id = $1)
		  AND u.is_active = true
		  AND u.id != $2 -- Not the author
		  AND u.id != $1 -- Not the old reviewer
		  AND u.id NOT IN (SELECT reviewer_id FROM pr_reviewers WHERE pr_id = $3) -- Not already assigned
		ORDER BY RANDOM() LIMIT 1
	`, req.OldUserID, authorID, req.ID).Scan(&newReviewerID)

	if err == pgx.ErrNoRows {
		writeError(w, "NO_CANDIDATE", "no active replacement candidate in team", http.StatusConflict)
		return
	} else if err != nil {
		writeError(w, "INTERNAL_ERROR", "Failed to find candidate: " + err.Error(), http.StatusInternalServerError)
		return
	}

	// 4. Swap
	_, err = tx.Exec(ctx, "DELETE FROM pr_reviewers WHERE pr_id=$1 AND reviewer_id=$2", req.ID, req.OldUserID)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
		return
	}
	_, err = tx.Exec(ctx, "INSERT INTO pr_reviewers (pr_id, reviewer_id) VALUES ($1, $2)", req.ID, newReviewerID)
	if err != nil {
		writeError(w, "INTERNAL_ERROR", err.Error(), http.StatusInternalServerError)
		return
	}

	tx.Commit(ctx)

	// Construct Response
	pr := domain.PullRequest{ID: req.ID, Name: "", AuthorID: authorID, Status: prStatus}
	// Fetch fresh list
	h.DB.QueryRow(ctx, "SELECT name FROM pull_requests WHERE id=$1", req.ID).Scan(&pr.Name)
	rows, _ := h.DB.Query(ctx, "SELECT reviewer_id FROM pr_reviewers WHERE pr_id=$1", req.ID)
	defer rows.Close()
	for rows.Next() {
		var rID string
		rows.Scan(&rID)
		pr.AssignedReviewers = append(pr.AssignedReviewers, rID)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"pr":          pr,
		"replaced_by": newReviewerID,
	})
}