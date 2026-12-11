package store

// schema is applied on every start-up; all statements are idempotent.
const schema = `
CREATE TABLE IF NOT EXISTS periods (
	id             INTEGER PRIMARY KEY,
	period         TEXT    NOT NULL UNIQUE,          -- 'YYYY-MM'
	year           INTEGER NOT NULL,
	month          INTEGER NOT NULL,
	source_file    TEXT,
	imported_at    TEXT,
	opening_balance INTEGER DEFAULT 0,
	closing_balance INTEGER DEFAULT 0,
	revenue_total  INTEGER DEFAULT 0,
	expenditure_total INTEGER DEFAULT 0,
	remittance     INTEGER DEFAULT 0,
	tx_count       INTEGER DEFAULT 0,
	origin         TEXT    NOT NULL DEFAULT 'excel',  -- excel (imported) | app (entered here)
	status         TEXT    NOT NULL DEFAULT 'open',   -- open | locked
	locked_at      TEXT,
	locked_by      TEXT
);
CREATE INDEX IF NOT EXISTS idx_periods_year ON periods(year, month);

CREATE TABLE IF NOT EXISTS categories (
	code        TEXT PRIMARY KEY,
	name_vi     TEXT NOT NULL,
	book_section TEXT NOT NULL,
	kind        TEXT NOT NULL DEFAULT 'expense',      -- expense
	gift        INTEGER NOT NULL DEFAULT 0,           -- 1 = member care (chăm lo)
	sort_order  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS transactions (
	id           INTEGER PRIMARY KEY,
	period_id    INTEGER NOT NULL REFERENCES periods(id) ON DELETE CASCADE,
	period       TEXT    NOT NULL,
	year         INTEGER NOT NULL,
	month        INTEGER NOT NULL,
	book_section TEXT    NOT NULL,
	category_code TEXT   NOT NULL,
	description  TEXT    NOT NULL,
	department   TEXT,
	amount       INTEGER NOT NULL,
	note         TEXT,
	doc_date     TEXT,                                -- ngày chứng từ YYYY-MM-DD
	doc_no       TEXT,                                -- số chứng từ / phiếu
	source_row   INTEGER,
	source       TEXT    NOT NULL DEFAULT 'import',   -- import | manual
	updated_at   TEXT
);
CREATE INDEX IF NOT EXISTS idx_tx_year   ON transactions(year, month);
CREATE INDEX IF NOT EXISTS idx_tx_period ON transactions(period_id);
CREATE INDEX IF NOT EXISTS idx_tx_cat    ON transactions(category_code);
CREATE INDEX IF NOT EXISTS idx_tx_dept   ON transactions(department);
CREATE INDEX IF NOT EXISTS idx_tx_sect   ON transactions(book_section);

CREATE TABLE IF NOT EXISTS summary_lines (
	id            INTEGER PRIMARY KEY,
	period_id     INTEGER NOT NULL REFERENCES periods(id) ON DELETE CASCADE,
	period        TEXT    NOT NULL,
	year          INTEGER NOT NULL,
	month         INTEGER NOT NULL,
	block         TEXT    NOT NULL,                   -- I | II | III
	line_code     TEXT    NOT NULL,
	label         TEXT    NOT NULL,
	amount        INTEGER NOT NULL DEFAULT 0,         -- phát sinh trong tháng
	amount_ytd    INTEGER NOT NULL DEFAULT 0,         -- lũy kế năm (theo sổ)
	sort_order    INTEGER NOT NULL DEFAULT 0,
	source        TEXT    NOT NULL DEFAULT 'import'
);
CREATE INDEX IF NOT EXISTS idx_sl_period ON summary_lines(period_id);
CREATE INDEX IF NOT EXISTS idx_sl_code ON summary_lines(line_code, year);

CREATE TABLE IF NOT EXISTS balance_items (
	id        INTEGER PRIMARY KEY,
	period_id INTEGER NOT NULL REFERENCES periods(id) ON DELETE CASCADE,
	period    TEXT    NOT NULL,
	label     TEXT    NOT NULL,
	amount    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS deposits (
	id         INTEGER PRIMARY KEY,
	period_id  INTEGER REFERENCES periods(id) ON DELETE SET NULL,
	source_file TEXT,
	year_group INTEGER,
	bank       TEXT,
	principal  INTEGER,
	rate       REAL,
	from_date  TEXT,
	to_date    TEXT,
	days       INTEGER,
	interest   REAL,
	note       TEXT
);
CREATE INDEX IF NOT EXISTS idx_dep_year ON deposits(year_group);

CREATE TABLE IF NOT EXISTS import_log (
	id          INTEGER PRIMARY KEY,
	source_file TEXT,
	period      TEXT,
	status      TEXT,                                  -- ok | error | skipped
	message     TEXT,
	tx_count    INTEGER DEFAULT 0,
	imported_at TEXT
);

CREATE TABLE IF NOT EXISTS users (
	id             INTEGER PRIMARY KEY,
	username       TEXT    NOT NULL UNIQUE,
	display_name   TEXT    NOT NULL,
	role           TEXT    NOT NULL,                   -- admin | accountant | viewer
	password_hash  TEXT    NOT NULL,
	totp_secret    TEXT,
	mfa_enabled    INTEGER NOT NULL DEFAULT 0,
	recovery_codes TEXT,                               -- JSON array of hashes
	token_version  INTEGER NOT NULL DEFAULT 1,         -- bump to revoke all JWTs
	disabled       INTEGER NOT NULL DEFAULT 0,
	password_gen   INTEGER NOT NULL DEFAULT 1,         -- 1 = must change at next login
	created_at     TEXT,
	updated_at     TEXT,
	last_login_at  TEXT
);

CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT
);

CREATE TABLE IF NOT EXISTS audit_log (
	id     INTEGER PRIMARY KEY,
	at     TEXT,
	actor  TEXT,
	role   TEXT,
	action TEXT,
	target TEXT,
	detail TEXT,
	ip     TEXT,
	status TEXT
);
CREATE INDEX IF NOT EXISTS idx_audit_at ON audit_log(at);

CREATE VIEW IF NOT EXISTS v_monthly AS
SELECT p.year, p.month, p.period,
       COALESCE(r.amount, 0)                  AS revenue,
       COALESCE(e.amount, 0)                  AS expenditure,
       p.opening_balance, p.closing_balance, p.remittance, p.tx_count
FROM periods p
LEFT JOIN (SELECT period, SUM(amount) amount FROM summary_lines
           WHERE line_code IN ('kinh_phi','doan_phi','lai_nh','thu_khac') GROUP BY period) r
       ON r.period = p.period
LEFT JOIN (SELECT period, SUM(amount) amount FROM summary_lines
           WHERE line_code IN ('phu_cap','hanh_chinh','phong_trao','tham_hoi','chi_khac') GROUP BY period) e
       ON e.period = p.period;

CREATE VIEW IF NOT EXISTS v_category_totals AS
SELECT t.year, t.period, t.book_section, t.category_code, c.name_vi, c.gift,
       COUNT(*)       AS item_count,
       SUM(t.amount)  AS amount
FROM transactions t
LEFT JOIN categories c ON c.code = t.category_code
GROUP BY t.year, t.period, t.book_section, t.category_code;
`
