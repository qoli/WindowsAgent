package scriptrunner

import (
	"strings"
	"testing"
)

func TestMerchantTallQuickNumber(t *testing.T) {
	light := strings.Fields("- 48 39 248a 239a 139a 139b 129b 129b 129b 129b 129b 139b 139a 239a 248a 39 48 -")
	heavy := strings.Fields("66 38 29 248a 138a 139b 139b 139b 139b 139b 139b 139b 139b 139b 138a 248a 29 39 57")
	for _, tc := range []struct {
		row  int
		zero []string
		bad  bool
		want string
	}{{701, heavy, false, "LEN2"}, {703, light, false, "LEN2"}, {701, heavy, true, "UNKNOWN"}, {680, heavy, false, "UNKNOWN"}} {
		f := &snapshotFrame{pixel: func(x, y int) int {
			if x == 978 && y >= 810 {
				return 0xd8c9a5
			}
			if v, ok := merchantTray(x, y, true, ""); ok {
				return v
			}
			switch {
			case y < 210:
				if x >= 439 && x <= 440 && y >= 189 && y <= 198 || x >= 442 && x <= 445 && (y == 186 || y == 193 || y == 202) || x >= 446 && x <= 447 && y >= 195 && y <= 199 {
					return 0xb7aaaa
				}
				return 0x934401
			case x >= 1408:
				return merchantButtonPixel(x, true)
			case y == 913 || y == 957:
				return 0xd8c9a5
			case x >= 985 && x < 998:
				if y == 928 && x >= 989 && x <= 992 || y >= 929 && y <= 930 && x >= 987 && x <= 992 || y >= 931 && y <= 942 && x >= 990 && x <= 992 || y >= 943 && y <= 944 && x >= 987 && x <= 996 {
					return 0xffffff
				}
			case x == 1011 && tc.row == 701 && y >= 918 && y <= 951:
				return 0xffffff
			case x >= 998 && x < 1011 && y >= 927 && y <= 945:
				if tc.bad {
					if x < 1002 && y >= 928 && y <= 944 {
						return 0xffffff
					}
					return 0
				}
				row := tc.zero[y-927]
				if row != "-" {
					for i := 0; i < len(row); i += 2 {
						l := strings.IndexByte("0123456789ab", row[i])
						r := strings.IndexByte("0123456789ab", row[i+1])
						if x-998 >= l && x-998 <= r {
							return 0xffffff
						}
					}
				}
			}
			return 0
		}}
		for _, dx := range []int{-1, 0, 1} {
			shifted := &snapshotFrame{pixel: func(x, y int) int {
				if x >= 976 && x < 1044 {
					x -= dx
				}
				return f.pixel(x, y)
			}}
			out, err := readSnapshotFrame(t, "merchant-state", shifted, map[string]any{"mode": "QUICK_NUMBER", "height": 4, "editorY": tc.row})
			if err != nil || out["state"] != tc.want || tc.want == "LEN2" && out["digits"] != "10" {
				t.Fatal(dx, tc, out, err)
			}
		}
	}
}

func TestMerchantQuickFieldRegistration(t *testing.T) {
	for _, height := range []int{1, 2, 3, 4} {
		for _, tc := range []struct {
			rail, caret int
			want        string
		}{
			{977, 984, "CARET"}, {978, 985, "CARET"}, {979, 986, "CARET"},
			{979, 985, "UNKNOWN"}, {976, 983, "UNKNOWN"}, {0, 985, "UNKNOWN"}, {-1, 985, "UNKNOWN"},
		} {
			f := &snapshotFrame{pixel: func(x, y int) int {
				if v, ok := merchantTray(x, y, true, ""); ok {
					return v
				}
				switch {
				case y < 210:
					if x >= 438 && x <= 448 && y >= 188 && y < 200 {
						return 0xbbbbbb
					}
					return 0x934401
				case x >= 1408:
					return merchantButtonPixel(x, false)
				case x == tc.rail || tc.rail == -1 && (x == 978 || x == 979) || height == 4 && (y == 913 || y == 957):
					return 0xd8c9a5
				case x == tc.caret:
					return 0xffffff
				}
				return 0
			}}
			in := map[string]any{"mode": "QUICK_EDITOR", "height": height}
			if height == 4 {
				in["editorY"] = 701
			}
			out, e := readSnapshotFrame(t, "merchant-state", f, in)
			if e != nil || out["state"] != tc.want {
				t.Fatal(height, tc, out, e)
			}
		}
	}
}
