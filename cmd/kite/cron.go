package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronSpec 是解析后的 5 或 6 字段 cron 表达式（秒 分 时 日 月 周 / 分 时 日 月 周）。
// 支持 *、*/n、a-b、a-b/n、逗号列表、月份与星期英文缩写（jan-dec / sun-sat）。
type CronSpec struct {
	second, minute, hour, dom, month, dow uint64
	domStar, dowStar                      bool
}

var cronMonthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

var cronDowNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
}

func parseCronField(raw string, min, max int, names map[string]int, isDow bool) (bits uint64, star bool, err error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return 0, false, errors.New("字段不能为空")
	}
	parseVal := func(s string) (int, error) {
		s = strings.TrimSpace(s)
		if n, ok := names[s]; ok {
			return n, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0, fmt.Errorf("无效取值 %q", s)
		}
		return n, nil
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return 0, false, errors.New("存在空的列表项")
		}
		step := 1
		rangePart := part
		if i := strings.Index(part, "/"); i >= 0 {
			if strings.Count(part, "/") > 1 {
				return 0, false, fmt.Errorf("步长格式无效：%q", part)
			}
			rangePart = part[:i]
			stepStr := strings.TrimSpace(part[i+1:])
			n, perr := strconv.Atoi(stepStr)
			if perr != nil || n <= 0 {
				return 0, false, fmt.Errorf("步长必须是正整数：%q", part)
			}
			step = n
		}
		var start, end int
		switch {
		case rangePart == "*":
			start, end = min, max
			if step == 1 && len(strings.Split(raw, ",")) == 1 {
				star = true
			}
		case strings.Contains(rangePart, "-"):
			if strings.Count(rangePart, "-") > 1 {
				return 0, false, fmt.Errorf("范围格式无效：%q", part)
			}
			ab := strings.SplitN(rangePart, "-", 2)
			a, aerr := parseVal(ab[0])
			b, berr := parseVal(ab[1])
			if aerr != nil || berr != nil {
				return 0, false, fmt.Errorf("范围格式无效：%q", part)
			}
			if a > b {
				return 0, false, fmt.Errorf("范围起点不能大于终点：%q", part)
			}
			start, end = a, b
		default:
			v, verr := parseVal(rangePart)
			if verr != nil {
				return 0, false, verr
			}
			if strings.Contains(part, "/") {
				// "5/15" 等价于 "5-max/15"
				start, end = v, max
			} else {
				start, end = v, v
			}
		}
		if isDow && end == 7 {
			end = 7 // 7 也代表周日，下面规范化
		}
		if start < min || end > max || start > end {
			return 0, false, fmt.Errorf("取值超出范围 %d-%d：%q", min, max, part)
		}
		for v := start; v <= end; v += step {
			vv := v
			if isDow && vv == 7 {
				vv = 0
			}
			bits |= 1 << uint(vv)
		}
	}
	if bits == 0 {
		return 0, false, errors.New("字段没有匹配任何值")
	}
	return bits, star, nil
}

// ParseCron 解析 cron 表达式（5 字段：分 时 日 月 周；6 字段：秒 分 时 日 月 周）。
func ParseCron(expr string) (*CronSpec, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 && len(fields) != 6 {
		return nil, fmt.Errorf("cron 表达式需要 5 或 6 个字段（当前 %d 个）", len(fields))
	}
	var secBits uint64 = 1
	var err error
	idx := 0
	if len(fields) == 6 {
		secBits, _, err = parseCronField(fields[0], 0, 59, nil, false)
		if err != nil {
			return nil, fmt.Errorf("秒字段：%w", err)
		}
		idx = 1
	}
	minBits, _, err := parseCronField(fields[idx], 0, 59, nil, false)
	if err != nil {
		return nil, fmt.Errorf("分字段：%w", err)
	}
	hourBits, _, err := parseCronField(fields[idx+1], 0, 23, nil, false)
	if err != nil {
		return nil, fmt.Errorf("时字段：%w", err)
	}
	domBits, domStar, err := parseCronField(fields[idx+2], 1, 31, nil, false)
	if err != nil {
		return nil, fmt.Errorf("日字段：%w", err)
	}
	monBits, _, err := parseCronField(fields[idx+3], 1, 12, cronMonthNames, false)
	if err != nil {
		return nil, fmt.Errorf("月字段：%w", err)
	}
	dowBits, dowStar, err := parseCronField(fields[idx+4], 0, 7, cronDowNames, true)
	if err != nil {
		return nil, fmt.Errorf("周字段：%w", err)
	}
	return &CronSpec{
		second: secBits, minute: minBits, hour: hourBits,
		dom: domBits, month: monBits, dow: dowBits,
		domStar: domStar, dowStar: dowStar,
	}, nil
}

func (c *CronSpec) dayMatches(t time.Time) bool {
	domOK := c.dom&(1<<uint(t.Day())) != 0
	dowOK := c.dow&(1<<uint(int(t.Weekday()))) != 0
	if c.domStar && c.dowStar {
		return true
	}
	if c.domStar {
		return dowOK
	}
	if c.dowStar {
		return domOK
	}
	// 标准 cron：日与周都限定时满足任一即可
	return domOK || dowOK
}

// Next 返回严格晚于 after 的下一次触发时间（秒精度，本地时区）。
// 5 年内找不到返回零值。
func (c *CronSpec) Next(after time.Time) time.Time {
	loc := after.Location()
	t := after.Truncate(time.Second).Add(time.Second)
	limit := t.AddDate(5, 0, 0)
	nextMonth := func(t time.Time) time.Time {
		y, m, _ := t.Date()
		m++
		if m > 12 {
			m = 1
			y++
		}
		return time.Date(y, time.Month(m), 1, 0, 0, 0, 0, loc)
	}
	for t.Before(limit) {
		if c.month&(1<<uint(int(t.Month()))) == 0 {
			t = nextMonth(t)
			continue
		}
		if !c.dayMatches(t) {
			y, m, d := t.Date()
			t = time.Date(y, m, d+1, 0, 0, 0, 0, loc)
			continue
		}
		if c.hour&(1<<uint(t.Hour())) == 0 {
			y, m, d := t.Date()
			t = time.Date(y, m, d, t.Hour()+1, 0, 0, 0, loc)
			continue
		}
		if c.minute&(1<<uint(t.Minute())) == 0 {
			y, m, d := t.Date()
			t = time.Date(y, m, d, t.Hour(), t.Minute()+1, 0, 0, loc)
			continue
		}
		if c.second&(1<<uint(t.Second())) == 0 {
			t = t.Add(time.Second)
			continue
		}
		return t
	}
	return time.Time{}
}
