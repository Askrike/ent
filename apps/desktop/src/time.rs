use std::time::{SystemTime, UNIX_EPOCH};

pub fn parse_rfc3339(value: &str) -> Option<i64> {
    let bytes = value.as_bytes();
    if bytes.len() < 19 {
        return None;
    }
    let number = |range: std::ops::Range<usize>| -> Option<i64> {
        value.get(range)?.parse::<i64>().ok()
    };
    let year = number(0..4)?;
    let month = number(5..7)?;
    let day = number(8..10)?;
    let hour = number(11..13)?;
    let minute = number(14..16)?;
    let second = number(17..19)?;
    let mut rest = &value[19..];
    if let Some(stripped) = rest.strip_prefix('.') {
        let digits = stripped.find(|c: char| !c.is_ascii_digit()).unwrap_or(stripped.len());
        rest = &stripped[digits..];
    }
    let offset = if rest.is_empty() || rest.starts_with('Z') || rest.starts_with('z') {
        0
    } else {
        let sign = if rest.starts_with('-') { -1 } else { 1 };
        let hours = rest.get(1..3)?.parse::<i64>().ok()?;
        let minutes = rest.get(4..6).and_then(|m| m.parse::<i64>().ok()).unwrap_or(0);
        sign * (hours * 3600 + minutes * 60)
    };
    Some(days_from_civil(year, month, day) * 86400 + hour * 3600 + minute * 60 + second - offset)
}

fn days_from_civil(year: i64, month: i64, day: i64) -> i64 {
    let year = if month <= 2 { year - 1 } else { year };
    let era = if year >= 0 { year } else { year - 399 } / 400;
    let yoe = year - era * 400;
    let mp = (month + 9) % 12;
    let doy = (153 * mp + 2) / 5 + day - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146097 + doe - 719468
}

pub fn now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or_default()
}

pub fn ago_phrase(value: &str) -> String {
    match ago(value).as_str() {
        "" => String::new(),
        "now" => "just now".into(),
        short => format!("{short} ago"),
    }
}

pub fn ago(value: &str) -> String {
    let Some(then) = parse_rfc3339(value) else {
        return String::new();
    };
    let delta = now() - then;
    if delta < 45 {
        "now".into()
    } else if delta < 3600 {
        format!("{}m", (delta + 30) / 60)
    } else if delta < 86400 {
        format!("{}h", delta / 3600)
    } else if delta < 86400 * 30 {
        format!("{}d", delta / 86400)
    } else {
        format!("{}mo", delta / (86400 * 30))
    }
}

pub fn until(value: &str) -> String {
    let Some(then) = parse_rfc3339(value) else {
        return String::new();
    };
    let delta = then - now();
    if delta <= 30 {
        "now".into()
    } else if delta < 3600 {
        format!("in {}m", (delta + 30) / 60)
    } else if delta < 86400 {
        let hours = delta / 3600;
        let minutes = (delta % 3600) / 60;
        if minutes == 0 || hours >= 6 {
            format!("in {hours}h")
        } else {
            format!("in {hours}h {minutes}m")
        }
    } else {
        format!("in {}d", (delta + 43200) / 86400)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_utc_and_offsets() {
        assert_eq!(parse_rfc3339("1970-01-01T00:00:00Z"), Some(0));
        assert_eq!(parse_rfc3339("2026-12-14T05:00:04.498Z"), Some(1797224404));
        assert_eq!(parse_rfc3339("2026-12-14T06:00:04+01:00"), Some(1797224404));
        assert_eq!(parse_rfc3339("garbage"), None);
    }
}

pub fn now_nanos() -> u128 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or_default()
}

pub fn day_label(value: &str) -> Option<String> {
    let month = value.get(5..7)?.parse::<usize>().ok()?;
    let day = value.get(8..10)?.parse::<u32>().ok()?;
    const MONTHS: [&str; 12] = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
    Some(format!("{day} {}", MONTHS.get(month.checked_sub(1)?)?))
}
