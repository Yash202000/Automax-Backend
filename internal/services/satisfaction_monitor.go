package services

import (
	"context"
	"log"
	"time"
)

// StartSatisfactionMonitor processes expired evaluation timers and pending resends on every
// tick until ctx is cancelled.
func StartSatisfactionMonitor(ctx context.Context, service SatisfactionService, interval time.Duration) {
	log.Printf("Satisfaction monitor interval: %s", interval)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if err := service.ProcessDue(ctx); err != nil {
				log.Printf("Satisfaction monitor failed: %v", err)
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return
			}
		}
	}()
}
