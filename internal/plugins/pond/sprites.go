package pond

// Pixel crabs: a Clawd-style crab (Claude Code's mascot, by Anthropic) after
// crab-band's (https://github.com/MaxHarfen/crab-band, MIT), redrawn at half
// its size. Drawn with octants (2 x 4 pixels a cell), a crab is 7 columns by
// 3 rows.
//
// A crab is 14 x 12 pixels. Rows 0-3 hold its hat, rows 4-9 its body and
// arms, rows 10-11 its legs, and columns 12-13 what it holds. In a picture
// '.' is empty and every other character is a colour from its legend.

const (
	spriteWidth  = 14
	spriteHeight = 12
	eyeColour    = "#1F1E1D"
	legTop       = 10
	armLeft      = 0
	armRight     = 10
	armTop       = 6
	armSize      = 2
	bodyTop      = 4
	// Legend colours that aren't #rrggbb.
	bodyInk   = "body"   // the crab's own colour
	accentInk = "accent" // the crab's accent, else the part's
)

// dropOrder is the pixel rows that a crab gives up, in turn, in a pane too
// short for it.
var dropOrder = []int{9, 8, 11, 0, 3, 7, 2, 1}

var bodyRows = []string{
	"..cccccccc..",
	"..ckcccckc..",
	"..cccccccc..",
	"..cccccccc..",
	"..cccccccc..",
	"..cccccccc..",
}

// legs has the leg columns, in the two pairs that step in turn.
var legs = [2][2]int{{2, 7}, {4, 9}}

// part is a piece of an outfit. One with more frames swaps them as the crab
// animates, and a fixed one stays put while the body bobs.
type part struct {
	x, y   int
	fixed  bool
	accent string // for accentInk when the crab has none
	frames [][]string
	legend map[byte]string
}

var outfits = map[string][]part{
	"wizard": {
		{x: 0, y: 0, frames: [][]string{{"......t.....", ".....ttt....", "....tYttt...", ".BBBBBBBBBB."}}, legend: map[byte]string{'t': "#8E7CE8", 'Y': "#F5C542", 'B': "#4E46A8"}},
		{x: 12, y: 1, frames: [][]string{{".Y", "..", ".n", "n.", "n."}, {"..", "..", ".n", "n.", "n."}}, legend: map[byte]string{'Y': "#F5C542", 'n': "#8A5A33"}},
	},
	"scientist": {
		{x: 0, y: 4, frames: [][]string{{"..GWGGGGWG.."}}, legend: map[byte]string{'G': "#6B6B6B", 'W': "#E8F4FF"}},
		{x: 12, y: 1, frames: [][]string{{".o", "..", "..", ".g", "gg", "LL", "LL"}, {"..", "o.", "..", ".g", "gg", "LL", "LL"}, {"..", "..", ".o", ".g", "gg", "LL", "LL"}}, legend: map[byte]string{'o': "#A8F0A8", 'g': "#CFE8F0", 'L': "#5BD15B"}},
	},
	"painter": {
		{x: 0, y: 1, frames: [][]string{{"......N.....", "....NNNNN...", "...NNNNNNN.."}}, legend: map[byte]string{'N': "#2F3E66"}},
		{x: 12, y: 2, frames: [][]string{{".r", ".h", "h.", "h."}, {".b", ".h", "h.", "h."}, {".y", ".h", "h.", "h."}, {".g", ".h", "h.", "h."}}, legend: map[byte]string{'r': "#E5484D", 'b': "#3D7DD8", 'y': "#F5C542", 'g': "#46A758", 'h': "#C9A26B"}},
	},
	"royal": {
		{x: 0, y: 2, frames: [][]string{{"...Y.YY.Y...", "...YYRRYY..."}}, legend: map[byte]string{'Y': "#F5C542", 'R': "#E5484D"}},
		{x: 11, y: 1, fixed: true, frames: [][]string{{"W"}, {"."}, {"."}}, legend: map[byte]string{'W': "#FFFFFF"}},
	},
	"cowboy": {
		{x: 0, y: 1, frames: [][]string{{"....HHHH....", "....BBBB....", ".HHHHHHHHHH."}}, legend: map[byte]string{'H': "#8A5A33", 'B': "#3D7DD8"}},
		{x: 11, y: 0, frames: [][]string{{".rr", "r.r", ".r.", ".r.", ".r."}, {"rr.", "r.r", "rr.", ".r.", ".r."}}, legend: map[byte]string{'r': "#D9B26B"}},
	},
	"ninja": {
		{x: 0, y: 4, frames: [][]string{{"..GGGGGGGG.."}}, legend: map[byte]string{'G': "#2FA36B"}},
		{x: 10, y: 3, frames: [][]string{{".G", "G."}, {"..", "GG"}}, legend: map[byte]string{'G': "#2FA36B"}},
		{x: 12, y: 6, fixed: true, frames: [][]string{{"s"}, {"."}}, legend: map[byte]string{'s': "#D0D6DC"}},
	},
	"musician": {
		{x: 0, y: 2, frames: [][]string{{"...GGGGGG...", "..G......G..", ".P........P.", ".P........P."}}, legend: map[byte]string{'G': "#8C8C8C", 'P': "#E05AA8"}},
		{x: 12, y: 0, fixed: true, frames: [][]string{{".n", "n.", "..", ".."}, {"..", ".n", "n.", ".."}, {"..", "..", ".n", "n."}}, legend: map[byte]string{'n': "#B57CF0"}},
	},
	"gardener": {
		{x: 0, y: 1, frames: [][]string{{"....SSSS....", "....GGGG....", "..SSSSSSSS.."}}, legend: map[byte]string{'S': "#E8C86A", 'G': "#46A758"}},
		{x: 12, y: 2, frames: [][]string{{".d", "..", ".C", "CC", "CC"}, {"..", ".d", ".C", "CC", "CC"}}, legend: map[byte]string{'d': "#5AB0F0", 'C': "#3FA34D"}},
	},
	"explorer": {
		{x: 0, y: 2, frames: [][]string{{"....HHHH....", ".HHBBBBBBHH."}}, legend: map[byte]string{'H': "#D8C9A0", 'B': "#8A7A50"}},
		{x: 12, y: 5, frames: [][]string{{"rW", "WW"}, {"WW", "Wr"}}, legend: map[byte]string{'W': "#F0F0F0", 'r': "#E5484D"}},
	},
	"planner": {
		{x: 12, y: 3, frames: [][]string{{"BB", "WW", "Wk", "WW", "kW"}}, legend: map[byte]string{'B': "#A47A4A", 'W': "#F0F0F0", 'k': "#6B6B6B"}},
	},
	"lookout": {
		{x: 11, y: 2, fixed: true, frames: [][]string{{".GG", "GWG", "GLG", ".GG", "h..", "h.."}, {".GG", "GLG", "GWG", ".GG", "h..", "h.."}}, legend: map[byte]string{'G': "#5B6EAE", 'W': "#E8F4FF", 'L': "#9CC8F0", 'h': "#8A5A33"}},
	},
	"builder": {
		{x: 0, y: 2, accent: "#F2D13A", frames: [][]string{{"...YYYYYY...", ".YYYYYYYYYY."}}, legend: map[byte]string{'Y': "accent"}},
		{x: 12, y: 2, frames: [][]string{{"WW", ".W", ".W", ".W"}, {"..", "WW", ".W", ".W"}}, legend: map[byte]string{'W': "#8FA3B0"}},
	},
	"coder": {
		{x: 0, y: 5, frames: [][]string{{"..cKKKKKKc.."}}, legend: map[byte]string{'K': "#1F1E1D", 'c': "body"}},
		{x: 11, y: 1, fixed: true, frames: [][]string{{"BBB", "BgB", "B.B", "BBB"}, {"BBB", "BgB", "BgB", "BBB"}, {"BBB", "B.B", "BgB", "BBB"}}, legend: map[byte]string{'B': "#2D4FA8", 'g': "#4FD16B"}},
	},
	"git": {
		{x: 10, y: 0, fixed: true, frames: [][]string{{"rrp", "r.p", "..p", "..p", "..p", "..p"}, {".rp", "rrp", "..p", "..p", "..p", "..p"}}, legend: map[byte]string{'r': "#F05033", 'p': "#9A9A9A"}},
	},
	"server": {
		{x: 12, y: 2, fixed: true, frames: [][]string{{"VV", "Vl", "VV", "V.", "VV", "Vl", "VV", "VV"}, {"VV", "V.", "VV", "Vl", "VV", "V.", "VV", "VV"}}, legend: map[byte]string{'V': "#6A5ACD", 'l': "#7CFC00"}},
	},
	"diver": {
		{x: 0, y: 5, frames: [][]string{{"..MkMMMMkM.."}}, legend: map[byte]string{'M': "#5AD0E6", 'k': "#1F1E1D"}},
		{x: 10, y: 0, frames: [][]string{{".o", "..", "y.", "y.", "y.", "y."}, {"o.", ".o", "y.", "y.", "y.", "y."}}, legend: map[byte]string{'o': "#BDEFFA", 'y': "#F5C542"}},
	},
	"sleeper": {
		{x: 0, y: 1, frames: [][]string{{"........CC..", "...CCCCC..W.", "..WWWWWWWW.."}}, legend: map[byte]string{'C': "#5B6EAE", 'W': "#F0F0F0"}},
	},
	"robot": {
		{x: 0, y: 1, frames: [][]string{{"......t.....", "......a.....", "......a....."}, {"............", "......a.....", "......a....."}}, legend: map[byte]string{'t': "#E5484D", 'a': "#9A9A9A"}},
	},
	"fire": {
		{x: 0, y: 0, frames: [][]string{{"...o..y.....", "..oyo.oo.o..", "..ooyooyooo."}, {"....o...o...", "...oyo.oyo..", "..oyoooyoo.."}}, legend: map[byte]string{'o': "#F2701A", 'y': "#F5C542"}},
	},
	"plain": {},
}
