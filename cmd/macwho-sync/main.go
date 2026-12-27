// Command macwho-sync downloads the IEEE and Bluetooth lists and writes the data files.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/parvez/macwho/internal/syncer"
)

func main() {
	dir := flag.String("dir", "data", "folder holding the data files")
	messages := flag.String("messages", "messages/messages.tsv", "file that says what Bluetooth broadcasts mean")
	flag.Parse()
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "macwho-sync:", err)
		os.Exit(1)
	}
	changed, err := syncer.Run(context.Background(), syncer.Config{
		Dir: *dir, Sources: syncer.IEEE, Companies: syncer.Companies, Services: syncer.Services, Names: syncer.Names, Messages: *messages, Now: time.Now(),
		Client: &http.Client{Timeout: 5 * time.Minute},
		Warn: func(err error) {
			// GitHub shows lines that start like this on the run's page.
			fmt.Println("::warning::Bluetooth list not updated:", err)
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "macwho-sync:", err)
		os.Exit(1)
	}
	fmt.Println("changed:", changed)
}
