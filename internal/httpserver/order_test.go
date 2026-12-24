package httpserver

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/png"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
)

// scene is a picture with something different everywhere and a plain border for
// trim to find. Its colours stay clear of black and white, where bright and
// contrast would clip.
func scene(w, h, border int, alpha bool) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{R: 128, G: 128, B: 128, A: 255}
			if x >= border && y >= border && x < w-border && y < h-border {
				c = color.NRGBA{R: uint8(70 + 110*x/w), G: uint8(70 + 110*y/h), B: uint8(80 + (x/7+y/5)%4*30), A: 255}
				if alpha {
					c.A = uint8(100 + 155*x/w)
				}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// orderServer serves dir with a slot per request the tests make at once.
func orderServer(t *testing.T, dir string, edit func(*security.Config)) *Server {
	t.Helper()
	s := newFullServerWith(t, dir, edit, nil)
	s.sem = make(chan struct{}, 8)
	return s
}

func fetchPNG(s *Server, name, chain string) (*image.NRGBA, []byte, error) {
	w := get(s, "/"+name+"?x-oss-process=image/"+chain+"/format,png")
	if w.Code != http.StatusOK {
		return nil, nil, fmt.Errorf("%s %s: %d %.200s", name, chain, w.Code, w.Body)
	}
	body := bytes.Clone(w.Body.Bytes())
	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	out := image.NewNRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	return out, body, nil
}

// apart returns how far two images of one size are from each other: the mean and
// the largest difference of a channel, with colours weighted by their alpha.
// Results of one computation rounded once or twice differ by 1 or 2, anywhere;
// those of a resample by more, at few places.
func apart(a, b *image.NRGBA) (mean float64, most int) {
	sum := 0
	for i := 0; i < len(a.Pix); i += 4 {
		for c := range 4 {
			x, y := int(a.Pix[i+c]), int(b.Pix[i+c])
			if c < 3 {
				x, y = x*int(a.Pix[i+3])/255, y*int(b.Pix[i+3])/255
			}
			d := max(x-y, y-x)
			sum += d
			most = max(most, d)
		}
	}
	return float64(sum) / float64(len(a.Pix)), most
}

func alike(a, b *image.NRGBA) bool {
	mean, most := apart(a, b)
	return most <= 2 || mean <= 0.6 && most <= 12
}

// steps carries out chains one request per action, each on the PNG the one
// before returned. It keeps what it has done, for chains that begin alike.
type steps struct {
	s    *Server
	dir  string
	mu   sync.Mutex
	done map[string]func() (step, error) // by source and chain
}

// step is what carrying out one action gave: a file, and the picture in it.
type step struct {
	file string
	img  *image.NRGBA
}

func (st *steps) do(name string, actions []string) (step, error) {
	if len(actions) == 0 {
		return step{file: name}, nil
	}
	key := name + "?" + strings.Join(actions, "/")
	st.mu.Lock()
	run, ok := st.done[key]
	if !ok {
		run = sync.OnceValues(func() (step, error) {
			n := len(actions) - 1
			before, err := st.do(name, actions[:n])
			if err != nil {
				return step{}, err
			}
			img, body, err := fetchPNG(st.s, before.file, actions[n])
			if err != nil {
				return step{}, err
			}
			file := fmt.Sprintf("%x.png", sha256.Sum256([]byte(key)))
			return step{file, img}, os.WriteFile(filepath.Join(st.dir, file), body, 0o644)
		})
		st.done[key] = run
	}
	st.mu.Unlock()
	return run()
}

// check fails unless the whole chain at once gives the same as its actions one
// at a time.
func (st *steps) check(name string, actions []string) error {
	chain := strings.Join(actions, "/")
	last, err := st.do(name, actions)
	if err != nil {
		return fmt.Errorf("%s one step at a time: %w", chain, err)
	}
	want := last.img
	got, _, err := fetchPNG(st.s, name, chain)
	if err != nil {
		return err
	}
	if got.Bounds() != want.Bounds() {
		return fmt.Errorf("%s %s: %v, want %v as one step at a time", name, chain, got.Bounds().Size(), want.Bounds().Size())
	}
	if !alike(got, want) {
		mean, most := apart(got, want)
		return fmt.Errorf("%s %s: differs from one step at a time by %.2f on average, %d at most", name, chain, mean, most)
	}
	return nil
}

func inParallel(t *testing.T, jobs []func() error) {
	t.Helper()
	work := make(chan func() error)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for job := range work {
				if err := job(); err != nil {
					t.Error(err)
				}
			}
		})
	}
	for _, job := range jobs {
		work <- job
	}
	close(work)
	wg.Wait()
}

// OSS carries out the actions of a chain in the order they are written. The
// pipeline has an order of its own, and used to apply it whatever the request
// said: `resize,w_200/crop,w_100,h_100` cropped first.
func TestActionsRunInTheOrderWritten(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "scene.png", scene(120, 80, 6, false))
	// Sizes whose centre crops land on whole pixels either way round.
	writePNG(t, dir, "alpha.png", scene(88, 112, 0, true))
	logo := image.NewNRGBA(image.Rect(0, 0, 24, 16))
	draw.Draw(logo, logo.Bounds(), image.NewUniform(color.NRGBA{R: 200, G: 40, B: 60, A: 255}), image.Point{}, draw.Src)
	writePNG(t, dir, "logo.png", logo)
	s := orderServer(t, dir, nil)

	actions := []string{
		"trim",
		"rotate,90", "rotate,30",
		"crop,x_10,y_5,w_60,h_50", "crop,w_40,h_40,g_center", "indexcrop,x_50,i_0",
		"resize,w_60", "resize,m_fixed,w_50,h_70", "resize,m_fill,w_50,h_50", "resize,p_150,limit_0",
		"resize,m_pad,w_70,h_70,color_B04040",
		"blur,r_5,s_2", "sharpen,60", "pixelate,8", "bright,12", "contrast,10",
		"circle,r_20", "rounded-corners,r_10",
		"watermark,text_SGVsbG8,size_16,g_nw,x_4,y_4",
		"watermark,image_" + base64.RawURLEncoding.EncodeToString([]byte("logo.png")) + ",g_se,x_4,y_4",
	}
	clash := func(chain []string) bool { // refused by Validate
		all := strings.Join(chain, "/")
		return strings.Contains(all, "circle") && strings.Contains(all, "rounded-corners")
	}
	st := &steps{s: s, dir: dir, done: map[string]func() (step, error){}}
	var jobs []func() error
	for _, name := range []string{"scene.png", "alpha.png"} {
		for _, a := range actions {
			for _, b := range actions {
				if chain := []string{a, b}; !clash(chain) {
					jobs = append(jobs, func() error { return st.check(name, chain) })
				}
			}
		}
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 120 {
		chain := make([]string, 3+rng.IntN(3))
		for i := range chain {
			chain[i] = actions[rng.IntN(len(actions))]
		}
		if !clash(chain) {
			jobs = append(jobs, func() error { return st.check("scene.png", chain) })
		}
	}
	inParallel(t, jobs)
}

// A photo is turned upright once, however many passes its chain takes.
func TestOrderWithOrientation(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "turned.jpg", withOrientation(jpegOf(t, scene(160, 120, 0, false)), 6))
	s := orderServer(t, dir, nil)
	_, upright, err := fetchPNG(s, "turned.jpg", "auto-orient,1")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "upright.png", upright)
	for _, chain := range []string{
		"resize,w_100/crop,w_50,h_80", "crop,w_80,h_90/rotate,90", "rotate,30/resize,w_90",
		"resize,w_100/crop,w_70,h_80/rotate,270/resize,w_60",
	} {
		got, _, err := fetchPNG(s, "turned.jpg", chain)
		if err != nil {
			t.Fatal(err)
		}
		want, _, err := fetchPNG(s, "upright.png", chain)
		if err != nil {
			t.Fatal(err)
		}
		if got.Bounds() != want.Bounds() {
			t.Errorf("%s: %v, want %v", chain, got.Bounds().Size(), want.Bounds().Size())
		} else if mean, _ := apart(got, want); mean > 1 {
			t.Errorf("%s: differs from the upright photo by %.2f on average", chain, mean)
		}
	}
}

// Large sources are read top to bottom only once. A later pass must not ask an
// earlier one for its lines again.
func TestOrderOnStreamedSource(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "large.jpg", jpegOf(t, scene(1600, 1200, 40, false)))
	s := orderServer(t, dir, nil)
	jobs := []func() error{}
	for chain, want := range map[string]string{
		"resize,w_400/crop,w_100,h_100":                    "100x100",
		"resize,w_400/rotate,90":                           "300x400",
		"resize,w_400/trim":                                "",
		"crop,w_1000,h_900/trim":                           "",
		"bright,10/trim/crop,w_90,h_80":                    "90x80",
		"crop,w_1000,h_800/rotate,90":                      "800x1000",
		"blur,r_3,s_2/crop,w_90,h_80,g_se":                 "90x80",
		"watermark,text_SGk/resize,w_300":                  "300x225",
		"rotate,30/resize,w_300":                           "",
		"circle,r_500/crop,w_90,h_80,g_se":                 "90x80",
		"indexcrop,y_500,i_1/indexcrop,x_500,i_2/trim":     "",
		"resize,m_pad,w_900,h_900/rounded-corners,r_30":    "900x900",
		"pixelate,9/resize,w_800/sharpen,60/rotate,180":    "800x600",
		"resize,w_800/resize,w_400/resize,w_200/rotate,90": "150x200",
	} {
		jobs = append(jobs, func() error {
			img, _, err := fetchPNG(s, "large.jpg", chain)
			if err != nil {
				return err
			}
			if got := fmt.Sprintf("%dx%d", img.Bounds().Dx(), img.Bounds().Dy()); want != "" && got != want {
				return fmt.Errorf("%s: %s, want %s", chain, got, want)
			}
			return nil
		})
	}
	inParallel(t, jobs)
}

// Every frame of an animation goes through every pass.
func TestOrderOfAnimation(t *testing.T) {
	dir := t.TempDir()
	colours := []color.Color{color.NRGBA{R: 200, A: 255}, color.NRGBA{G: 200, A: 255}, color.NRGBA{B: 200, A: 255}}
	g := &gif.GIF{}
	for i := range colours {
		frame := image.NewPaletted(image.Rect(0, 0, 60, 40), colours)
		for p := range frame.Pix {
			frame.Pix[p] = uint8(i)
		}
		g.Image, g.Delay = append(g.Image, frame), append(g.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "anim.gif", buf.Bytes())
	s := orderServer(t, dir, nil)
	for chain, want := range map[string]image.Point{
		"resize,w_30/crop,w_20,h_10":                                      {X: 20, Y: 10},
		"resize,w_30/rotate,90":                                           {X: 20, Y: 30},
		"watermark,text_SGk,size_10/resize,w_30":                          {X: 30, Y: 20},
		"crop,w_20,h_30/rotate,90/resize,w_15/watermark,text_SGk,size_10": {X: 15, Y: 10},
	} {
		w := get(s, "/anim.gif?x-oss-process=image/"+chain)
		out, err := gif.DecodeAll(w.Body)
		if err != nil {
			t.Errorf("%s: %d %v", chain, w.Code, err)
			continue
		}
		if len(out.Image) != len(colours) || out.Config.Width != want.X || out.Config.Height != want.Y {
			t.Errorf("%s: %d frames of %dx%d, want %d of %v", chain, len(out.Image), out.Config.Width, out.Config.Height, len(colours), want)
			continue
		}
		for i, frame := range out.Image {
			r, gr, b, _ := frame.At(1, 1).RGBA()
			wr, wg, wb, _ := colours[i].RGBA()
			if max(r, wr)-min(r, wr) > 0x1400 || max(gr, wg)-min(gr, wg) > 0x1400 || max(b, wb)-min(b, wb) > 0x1400 {
				t.Errorf("%s: frame %d is %v, want about %v", chain, i, frame.At(1, 1), colours[i])
			}
		}
	}
}

// What a deployment does to every result, it does to the finished image and not
// to what a later action starts from.
func TestOrderAndDeploymentSettings(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "scene.png", scene(200, 160, 0, false))
	plain := orderServer(t, dir, nil)
	const chain = "resize,w_160/crop,w_100,h_90/rotate,90"
	_, finished, err := fetchPNG(plain, "scene.png", chain)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "finished.png", finished)

	bounded := orderServer(t, dir, func(c *security.Config) { c.MaxResultDimension = 50 })
	marked := watermarkedServer(t, dir)
	for name, s := range map[string]*Server{"IXOSS_MAX_RESULT_DIMENSION": bounded, "a fixed watermark": marked} {
		got, _, err := fetchPNG(s, "scene.png", chain)
		if err != nil {
			t.Fatal(err)
		}
		want, _, err := fetchPNG(s, "finished.png", "quality,q_90")
		if err != nil {
			t.Fatal(err)
		}
		if got.Bounds() != want.Bounds() {
			t.Errorf("%s: %v, want %v", name, got.Bounds().Size(), want.Bounds().Size())
		} else if !alike(got, want) {
			mean, most := apart(got, want)
			t.Errorf("%s: differs from the finished image by %.2f on average, %d at most", name, mean, most)
		}
		if unmarked, _, err := fetchPNG(plain, "finished.png", "quality,q_90"); err != nil {
			t.Fatal(err)
		} else if s == marked {
			if mean, _ := apart(got, unmarked); mean < 0.5 {
				t.Errorf("%s: not there", name)
			}
		}
	}
}

func watermarkedServer(t *testing.T, dir string) *Server {
	t.Helper()
	logo := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	draw.Draw(logo, logo.Bounds(), image.NewUniform(color.NRGBA{R: 250, A: 255}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, logo); err != nil {
		t.Fatal(err)
	}
	sc := security.NewDefaultConfig()
	checker, err := security.New(&sc)
	if err != nil {
		t.Fatal(err)
	}
	pc := processing.NewDefaultConfig()
	s, err := New(Config{Root: dir, MaxSourceBytes: 100 << 20, HeaderChecker: checker,
		FixedWatermark: auximageprovider.StaticConfig{Base64Data: base64.StdEncoding.EncodeToString(buf.Bytes())}},
		func(p auximageprovider.Provider) (*processing.Processor, error) {
			return processing.New(&pc, checker, p)
		})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// A free rotation doubles the canvas at worst. Asking for one after another must
// not get past the bound on what a request may make of a small image.
func TestRepeatedRotationIsBounded(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "photo.jpg", testJPEG(t, 64, 48, 0))
	s := newFullServer(t, dir, nil)
	for _, chain := range []string{
		"resize,m_pad,w_16384,h_1024,limit_0/rotate,45",
		"resize,m_fixed,w_4096,h_4096,limit_0/rotate,45/rotate,45",
		"resize,m_fixed,w_16384,h_1024,limit_0/crop,w_16384,h_1000/rotate,45",
	} {
		w := get(s, "/photo.jpg?x-oss-process=image/"+chain)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `\"rotate\" would turn`) {
			t.Errorf("%s: %d %.200s", chain, w.Code, w.Body)
		}
	}
}
