// Package settings holds FreeView's user configuration: which action each
// mouse gesture and keyboard shortcut runs, and the viewer's preferences.
// It is stored as YAML so users can also edit it by hand.
package settings

import (
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

// Action names something the viewer can do. The string is stored in the
// configuration file, so existing values must stay stable.
type Action string

const (
	None         Action = "none"
	Next         Action = "next"
	Previous     Action = "previous"
	First        Action = "first"
	Last         Action = "last"
	ZoomIn       Action = "zoom_in"
	ZoomOut      Action = "zoom_out"
	ZoomFit      Action = "zoom_fit"
	ZoomOriginal Action = "zoom_original"
	RotateLeft   Action = "rotate_left"
	RotateRight  Action = "rotate_right"
	FlipH        Action = "flip_horizontal"
	FlipV        Action = "flip_vertical"
	FullScreen   Action = "full_screen"
	Escape       Action = "escape" // leaves full screen, else closes the window (Honeyview's Esc)
	Close        Action = "close"
	Minimize     Action = "minimize"
	Open         Action = "open"
	Reveal       Action = "reveal"
	Delete       Action = "delete"
	CopyPath     Action = "copy_path"
	CopyImage    Action = "copy_image"
	Slideshow    Action = "slideshow"
	Info         Action = "info"
	Menu         Action = "menu"
	Preferences  Action = "preferences"
	AlwaysOnTop  Action = "always_on_top" // toggles the window above all others
	TitleBar     Action = "title_bar"     // shows or hides the window's title bar
	Navigator    Action = "navigator"     // shows or hides the overview of the whole image
	Filmstrip    Action = "filmstrip"     // shows or hides the strip of thumbnails
	Rename       Action = "rename"
	CopyTo       Action = "copy_to"      // copies the image into the target folder
	MoveTo       Action = "move_to"      // moves the image into the target folder
	OpenWith     Action = "open_with"    // opens the image in the external editor
	Properties   Action = "properties"   // Explorer's properties dialog
	ExportVideo  Action = "export_video" // saves the clip of a motion photo as it is
	Edit         Action = "edit"         // opens the in-app light editor
	Export       Action = "export"       // exports the current image or folder selection
	Print        Action = "print"        // opens print preview and batch printing
	AnimPause    Action = "anim_pause"   // pauses or resumes an animation
	AnimPrev     Action = "anim_prev"    // the animation's previous frame, pausing it
	AnimNext     Action = "anim_next"    // the animation's next frame, pausing it
	AnimFaster   Action = "anim_faster"
	AnimSlower   Action = "anim_slower"
)

// Actions lists every action in the order the preferences window shows them.
var Actions = []Action{Next, Previous, First, Last, ZoomIn, ZoomOut, ZoomFit, ZoomOriginal,
	RotateLeft, RotateRight, FlipH, FlipV, FullScreen, Escape, Close, Minimize, Open, Reveal,
	Delete, CopyPath, CopyImage, Rename, CopyTo, MoveTo, OpenWith, Properties, ExportVideo, Edit, Export, Print,
	Slideshow, AnimPause, AnimPrev, AnimNext, AnimFaster, AnimSlower,
	Info, Navigator, Filmstrip, AlwaysOnTop, TitleBar, Menu, Preferences}

// Gesture is a mouse input that can be bound to an action.
type Gesture string

const (
	WheelUp         Gesture = "wheel_up"
	WheelDown       Gesture = "wheel_down"
	CtrlWheelUp     Gesture = "ctrl_wheel_up"
	CtrlWheelDown   Gesture = "ctrl_wheel_down"
	ShiftWheelUp    Gesture = "shift_wheel_up"
	ShiftWheelDown  Gesture = "shift_wheel_down"
	AltWheelUp      Gesture = "alt_wheel_up"
	AltWheelDown    Gesture = "alt_wheel_down"
	MiddleClick     Gesture = "middle_click"
	BackButton      Gesture = "back_button"    // XBUTTON1
	ForwardButton   Gesture = "forward_button" // XBUTTON2
	LeftDoubleClick Gesture = "left_double_click"
	RightClick      Gesture = "right_click"
)

// Gestures lists every gesture in display order.
var Gestures = []Gesture{WheelUp, WheelDown, CtrlWheelUp, CtrlWheelDown, ShiftWheelUp, ShiftWheelDown,
	AltWheelUp, AltWheelDown, MiddleClick, BackButton, ForwardButton, LeftDoubleClick, RightClick}

// Fit says how an image is scaled when it is shown.
type Fit string

const (
	FitShrink   Fit = "shrink"   // shrink large images to the window, keep small ones at 100%
	FitWindow   Fit = "window"   // scale every image to fill the window
	FitOriginal Fit = "original" // always 100%
)

// Sort orders the images of a folder or archive.
type Sort string

const (
	SortName     Sort = "name" // Explorer's natural order
	SortModified Sort = "modified"
	SortSize     Sort = "size"
)

// TitlePlace says where the hover title shows along the window's top.
type TitlePlace string

const (
	TitleLeft   TitlePlace = "left"
	TitleCenter TitlePlace = "center"
	TitleRight  TitlePlace = "right"
)

// InfoPosition keeps the last freely dragged position when a corner is selected.
// X and Y are fractions of the space in which the whole panel can move.
type InfoPosition struct {
	Anchor string  `yaml:"anchor"`
	X      float32 `yaml:"x"`
	Y      float32 `yaml:"y"`
}

const (
	InfoTopLeft     = "top-left"
	InfoTopRight    = "top-right"
	InfoBottomLeft  = "bottom-left"
	InfoBottomRight = "bottom-right"
	InfoCustom      = "custom"
)

// MinBottomTrigger and MaxBottomTrigger bound BottomTrigger, in points:
// a narrow zone opens the bottom panels late, a tall one early.
const (
	MinBottomTrigger = 4
	MaxBottomTrigger = 160
)

// AnimationSpeeds are the playback speeds offered, slowest first; the
// faster and slower actions step through them.
var AnimationSpeeds = []float64{0.25, 0.5, 0.75, 1, 1.5, 2, 4}

// Config is the whole configuration file.
type Config struct {
	Fit              Fit                 `yaml:"fit"`
	Sort             Sort                `yaml:"sort"`
	SortDescending   bool                `yaml:"sort_descending"`
	Loop             bool                `yaml:"loop"`
	SlideshowSeconds float64             `yaml:"slideshow_seconds"`
	ZoomStep         float64             `yaml:"zoom_step"` // multiplier per zoom step, such as 1.25
	ShowInfo         bool                `yaml:"show_info"`
	InfoPosition     InfoPosition        `yaml:"info_position"`
	ConfirmDelete    bool                `yaml:"confirm_delete"`
	AlwaysOnTop      bool                `yaml:"always_on_top"`
	ShowTitleBar     bool                `yaml:"show_title_bar"`    // false: Honeyview's borderless window
	HoverTitle       bool                `yaml:"hover_title"`       // without the title bar, the mouse at the top shows the full title
	HoverTitlePlace  TitlePlace          `yaml:"hover_title_place"` // where the hover title shows: left, center or right
	RememberWindow   bool                `yaml:"remember_window"`   // open the viewer at its last size and place
	OpenMaximized    bool                `yaml:"open_maximized"`    // maximize the viewer as it opens
	MultipleWindows  bool                `yaml:"multiple_windows"`  // each launch opens its own window (qView's multiple instances); read as FreeView starts
	AutoUpdate       bool                `yaml:"auto_update"`       // opt in to automatic checks; manual checks remain available
	DesignPreviews   bool                `yaml:"design_previews"`   // opt in to the bundled design-file preview engine, separately from Explorer
	Navigator        bool                `yaml:"navigator"`         // the overview at the bottom right while the image overflows the window
	Filmstrip        bool                `yaml:"filmstrip"`         // the strip of thumbnails the mouse at the bottom shows
	BottomTrigger    int                 `yaml:"bottom_trigger"`    // points above the bottom edge where the pointer opens the strip and toolbar
	BottomToolbar    bool                `yaml:"bottom_toolbar"`    // opt-in navigation and zoom controls at the bottom edge
	SmoothZoom       bool                `yaml:"smooth_zoom"`       // resample the still view at screen resolution
	ColorManagement  bool                `yaml:"color_management"`  // convert embedded ICC profiles to the monitor's
	EdgeClicks       bool                `yaml:"edge_clicks"`       // a click at the left or right edge moves, at a top corner turns
	ExternalEditor   string              `yaml:"external_editor"`   // program Open with runs
	TargetFolder     string              `yaml:"target_folder"`     // where Copy to and Move to put images; asked for when empty
	AnimationSpeed   float64             `yaml:"animation_speed"`   // playback speed of animations, 1 is normal
	UIFont           string              `yaml:"ui_font,omitempty"` // optional user UI font family taking precedence over the bundled default stack
	Mouse            map[Gesture]Action  `yaml:"mouse"`
	Keys             map[Action][]string `yaml:"keys"`
}

// Default returns the configuration a new user starts with. Its mouse
// bindings follow Honeyview's: the wheel moves between images, Ctrl+wheel
// zooms, the middle button closes and the side buttons move back and forth.
func Default() Config {
	return Config{
		Fit: FitShrink, Sort: SortName, Loop: true, SlideshowSeconds: 3, ZoomStep: 1.25,
		ShowInfo: false, ConfirmDelete: true, HoverTitle: true, HoverTitlePlace: TitleRight, RememberWindow: true,
		// The overview, thumbnails and bottom toolbar are opt-in,
		// keeping the window as bare as qView's.
		Navigator: false, Filmstrip: false, BottomToolbar: false, SmoothZoom: true, ColorManagement: true, AnimationSpeed: 1,
		BottomTrigger: 40,
		InfoPosition:  InfoPosition{Anchor: InfoTopRight, X: 0.5, Y: 0.5},
		Mouse: map[Gesture]Action{
			WheelUp: Previous, WheelDown: Next, CtrlWheelUp: ZoomIn, CtrlWheelDown: ZoomOut,
			ShiftWheelUp: RotateLeft, ShiftWheelDown: RotateRight, AltWheelUp: First, AltWheelDown: Last,
			MiddleClick: Close, BackButton: Previous, ForwardButton: Next,
			LeftDoubleClick: FullScreen, RightClick: Menu,
		},
		Keys: map[Action][]string{
			Next:         {"right", "pagedown", "space"},
			Previous:     {"left", "pageup", "backspace"},
			First:        {"home"},
			Last:         {"end"},
			ZoomIn:       {"=", "ctrl+="},
			ZoomOut:      {"-", "ctrl+-"},
			ZoomFit:      {"/", "ctrl+0"},
			ZoomOriginal: {"*", "ctrl+1"},
			RotateLeft:   {"ctrl+l"},
			RotateRight:  {"ctrl+r"},
			FlipH:        {"ctrl+shift+f"},
			FlipV:        {"ctrl+f"},
			FullScreen:   {"enter", "f11"},
			Escape:       {"escape"},
			Close:        {"ctrl+w"},
			Minimize:     {"ctrl+m"},
			Open:         {"ctrl+o"},
			Reveal:       {"ctrl+e"},
			Delete:       {"delete"},
			CopyPath:     {"ctrl+shift+c"},
			CopyImage:    {"ctrl+c"},
			Slideshow:    {"s"},
			Info:         {"i", "tab"},
			Rename:       {"f2"},
			CopyTo:       {"f7"},
			MoveTo:       {"f8"},
			OpenWith:     {"ctrl+shift+e"},
			Properties:   {"alt+enter"},
			ExportVideo:  {},
			Edit:         {},
			Export:       {"ctrl+shift+s"},
			Print:        {"ctrl+shift+p"},
			AnimPause:    {"k"},
			AnimPrev:     {"j"},
			AnimNext:     {"l"},
			AnimFaster:   {"]"},
			AnimSlower:   {"["},
			Navigator:    {"n"},
			Filmstrip:    {"t"},
			AlwaysOnTop:  {},
			TitleBar:     {},
			Menu:         {},
			Preferences:  {"p", "ctrl+p"},
		},
	}
}

// Path is where the configuration lives: %APPDATA%\FreeView\config.yaml.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "FreeView", "config.yaml"), nil
}

// Load reads the file at path over the defaults: a missing file, key or
// gesture keeps its default, so new options reach existing users. A file
// that cannot be parsed is an error rather than a silent reset.
func Load(path string) (Config, error) {
	c := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	// Keep explicit bindings separate: a new default must not silently
	// compete with a shortcut the user assigned in an older version.
	defaultKeys := c.Keys
	c.Keys = nil
	if err := yaml.Unmarshal(data, &c); err != nil {
		return Default(), err
	}
	assigned := map[string]bool{}
	for action, keys := range c.Keys {
		if _, known := defaultKeys[action]; !known {
			continue
		}
		for _, key := range keys {
			assigned[strings.ToLower(key)] = true
		}
	}
	for action, keys := range defaultKeys {
		if custom, ok := c.Keys[action]; ok {
			defaultKeys[action] = custom
		} else {
			defaultKeys[action] = slices.DeleteFunc(keys, func(key string) bool { return assigned[strings.ToLower(key)] })
		}
	}
	c.Keys = defaultKeys
	return c.normalized(), nil
}

func mergeMap[K comparable, V any](base, over map[K]V) map[K]V {
	out := make(map[K]V, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

// normalized replaces values the viewer cannot use with defaults.
func (c Config) normalized() Config {
	d := Default()
	if !slices.Contains([]Fit{FitShrink, FitWindow, FitOriginal}, c.Fit) {
		c.Fit = d.Fit
	}
	if !slices.Contains([]Sort{SortName, SortModified, SortSize}, c.Sort) {
		c.Sort = d.Sort
	}
	if !slices.Contains([]TitlePlace{TitleLeft, TitleCenter, TitleRight}, c.HoverTitlePlace) {
		c.HoverTitlePlace = d.HoverTitlePlace
	}
	if !slices.Contains([]string{InfoTopLeft, InfoTopRight, InfoBottomLeft, InfoBottomRight, InfoCustom}, c.InfoPosition.Anchor) {
		c.InfoPosition.Anchor = d.InfoPosition.Anchor
	}
	if !(c.InfoPosition.X >= 0 && c.InfoPosition.X <= 1 && c.InfoPosition.Y >= 0 && c.InfoPosition.Y <= 1) {
		c.InfoPosition.X, c.InfoPosition.Y = d.InfoPosition.X, d.InfoPosition.Y
	}
	// Timers use nanosecond durations; non-finite or overflowing values
	// otherwise become immediate timers and can spin through the folder.
	if math.IsNaN(c.SlideshowSeconds) || c.SlideshowSeconds < 0.5 || c.SlideshowSeconds >= float64(math.MaxInt64)/1e9 {
		c.SlideshowSeconds = d.SlideshowSeconds
	}
	if math.IsNaN(c.ZoomStep) || c.ZoomStep <= 1 || c.ZoomStep > 4 {
		c.ZoomStep = d.ZoomStep
	}
	if c.BottomTrigger < MinBottomTrigger || c.BottomTrigger > MaxBottomTrigger {
		c.BottomTrigger = d.BottomTrigger
	}
	if !slices.Contains(AnimationSpeeds, c.AnimationSpeed) {
		c.AnimationSpeed = d.AnimationSpeed
	}
	c.UIFont = strings.TrimSpace(c.UIFont)
	for g, a := range c.Mouse {
		if !slices.Contains(Gestures, g) {
			delete(c.Mouse, g)
		} else if a != None && !slices.Contains(Actions, a) {
			c.Mouse[g] = None
		}
	}
	for a := range c.Keys {
		if !slices.Contains(Actions, a) {
			delete(c.Keys, a)
		}
	}
	return c
}

// Save writes c to path.
func Save(path string, c Config) error { return writeYAML(path, c) }

var writeMu sync.Mutex // Windows rejects simultaneous replacements of one destination

// writeYAML writes v to path, through a temporary file so a crash never
// leaves a half-written file.
func writeYAML(path string, v any) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	data, err := yaml.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Multiple windows/processes may save together. Each write owns its
	// temporary file, so another writer cannot truncate or rename it.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".freeview-settings-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Clone returns a copy of c whose maps can be changed without touching c.
func (c Config) Clone() Config {
	c.Mouse = mergeMap(c.Mouse, nil)
	keys := make(map[Action][]string, len(c.Keys))
	for a, k := range c.Keys {
		keys[a] = slices.Clone(k)
	}
	c.Keys = keys
	return c
}
