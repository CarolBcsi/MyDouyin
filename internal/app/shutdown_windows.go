package app

import (
	"log"
	"time"

	"douyin/internal/media"
)

func init() {
	shutdownPlayback = func() bool {
		stopped := media.ShutdownPlayback(2 * time.Second)
		if !stopped {
			log.Print("media: timed out waiting for playback shutdown")
		}
		return stopped
	}
}
