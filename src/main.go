package main

import (
	"log"
	"net/http"
	"pr-reviewer/src/handlers"
	"pr-reviewer/src/infrastructure"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func main() {
	
	dbPool, err := infrastructure.NewPostgresDB()
	if err != nil {
		log.Fatalf("Unable to connect to database: %v\n", err)
	}
	defer dbPool.Close()

	log.Println("Connected to Database")

	teamHandler := &handlers.TeamHandler{DB: dbPool}
	userHandler := &handlers.UserHandler{DB: dbPool}
	prHandler := &handlers.PRHandler{DB: dbPool}

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	r.Post("/team/add", teamHandler.CreateTeam)
	r.Get("/team/get", teamHandler.GetTeam)
	
	r.Post("/users/setIsActive", userHandler.SetIsActive)
	r.Get("/users/getReview", userHandler.GetReview)

	r.Post("/pullRequest/create", prHandler.Create)
	r.Post("/pullRequest/merge", prHandler.Merge)
	r.Post("/pullRequest/reassign", prHandler.Reassign)

	log.Println("Server starting on :8080")
	if err := http.ListenAndServe(":8080", r); err != nil {
		log.Fatal(err)
	}
}