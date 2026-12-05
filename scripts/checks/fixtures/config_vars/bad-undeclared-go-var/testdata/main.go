package main

func main() {
	_ = cfg.String("LISTEN_ADDR", ":8080")
	_ = cfg.Required("GITLAB_URL")
	_ = os.Getenv("APP_SECRET")
	_ = os.Getenv("SEARCH_TIMEOUT")
}
