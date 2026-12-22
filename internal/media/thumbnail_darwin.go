//go:build darwin && !ios

package media

import (
	"errors"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// thumbnailTimeout is how long QuickLook may take over one file, as one on
// a drive that sleeps does.
const thumbnailTimeout = 20 * time.Second

type cgSize struct{ W, H float64 }

var quickLook = sync.OnceValue(func() error {
	for _, p := range []string{"AppKit", "QuickLookThumbnailing"} {
		if _, err := purego.Dlopen("/System/Library/Frameworks/"+p+".framework/"+p, purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			return err
		}
	}
	return nil
})

// FileThumbnail is a JPEG of a picture of the video file at path, within
// edge pixels a side, as Finder shows it. QuickLook decodes it in its own
// process, away from the players here. It fails for a file QuickLook has no
// picture of.
func FileThumbnail(path string, edge int) ([]byte, error) {
	if err := quickLook(); err != nil {
		return nil, err
	}
	defer autorelease()()
	const (
		thumbnail  = 1 << 2 // QLThumbnailGenerationRequestRepresentationTypeThumbnail: no file icon
		formatJPEG = 3      // NSBitmapImageFileTypeJPEG
	)
	url := objc.ID(clsURL).Send(sel("fileURLWithPath:"), nsString(path))
	req := objc.ID(objc.GetClass("QLThumbnailGenerationRequest")).Send(sel("alloc")).
		Send(sel("initWithFileAtURL:size:scale:representationTypes:"), url, cgSize{float64(edge), float64(edge)}, float64(1), thumbnail)
	if req == 0 {
		return nil, errors.New("media: no thumbnail request")
	}
	defer req.Send(sel("release"))

	done := make(chan []byte, 1)
	block := objc.NewBlock(func(_ objc.Block, rep, _ objc.ID) {
		defer autorelease()()
		var jpg []byte
		if rep != 0 {
			bitmap := objc.ID(objc.GetClass("NSBitmapImageRep")).Send(sel("alloc")).Send(sel("initWithCGImage:"), rep.Send(sel("CGImage")))
			if data := bitmap.Send(sel("representationUsingType:properties:"), formatJPEG, nsDict()); data != 0 {
				if n := objc.Send[int](data, sel("length")); n > 0 {
					jpg = append(jpg, unsafe.Slice(objc.Send[*byte](data, sel("bytes")), n)...)
				}
			}
			bitmap.Send(sel("release"))
		}
		done <- jpg
	})
	generator := objc.ID(objc.GetClass("QLThumbnailGenerator")).Send(sel("sharedGenerator"))
	generator.Send(sel("generateBestRepresentationForRequest:completionHandler:"), req, block)
	select {
	case jpg := <-done:
		block.Release()
		if jpg == nil {
			return nil, errors.New("media: no thumbnail of " + path)
		}
		return jpg, nil
	case <-time.After(thumbnailTimeout):
		generator.Send(sel("cancelRequest:"), req) // it may still answer, so the block stays
		return nil, errors.New("media: thumbnail timed out: " + path)
	}
}
