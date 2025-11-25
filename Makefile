.PHONY: run build test clean

# Название приложения
APP_NAME=pr-service

# Сборка и запуск в Docker (основная команда для проверяющего)
run:
	docker-compose up --build -d
	@echo "Service is running on http://localhost:8080"

# Остановка Docker
stop:
	docker-compose down

# Очистка локальных бинарников (если есть)
clean:
	rm -f main
	docker-compose down -v