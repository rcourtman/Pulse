package notifications

// processBatch runs one delivery pass and waits for the workers it started.
func (nq *NotificationQueue) processBatch() {
	nq.startDeliveries().Wait()
}
