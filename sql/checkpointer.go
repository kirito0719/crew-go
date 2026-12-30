package sql

import (
	"context"
	dbsql "database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"crew-go/compose_v2"
)

// DefaultCheckpointTable 是 Checkpointer 默认表名.
const DefaultCheckpointTable = "crew_checkpoint"

// Checkpointer 是 compose_v2.Checkpointer 接口的 SQL 共享实现.
//
// **存储设计**:
//   - 列 (sid, ns, parent_ns, status, schema_ver, graph_id, created_at,
//     payload) — metadata 单独列让 SQL 高效查询 (ListPending),
//     payload 默认保存完整 JSON，SQLite 可用 [WithSQLiteCheckpointChunks] 按槽分块
//   - PRIMARY KEY (sid, ns) — 业务 SaveNS 触发 UPSERT, sid+ns 二级寻址
//
// **业务接入**:
//
//	import (
//	    _ "github.com/jackc/pgx/v5/stdlib"
//	    sqlstd "database/sql"
//	    agentSQL "crew-go/sql"
//	)
//
//	db, _ := sqlstd.Open("pgx", "postgres://...")
//	cp := agentSQL.NewCheckpointer(db, agentSQL.Postgres{})
//	cp.Setup(ctx) // 创建表 + 索引
//
// 默认测试在 SQLite 上运行 Checkpointer 一致性套件。PostgreSQL 与 MySQL 的真库测试使用
// integration 标签，并覆盖任务租约与双进程续跑。业务可通过
// [crew-go/compose_v2/checkpointer_conformance.RunCheckpointerTests] 验证自己的存储实现。
//
// 各种存储模式共用 [compose_v2.MarshalCheckpoint]，元数据和存档正文在同一事务中写入。
// SQLite 读写、删除和任务租约会拒绝非法 UTF-8 键以及数据库转码无法保真的键。
// SQLite 读取快照时还核对主行元数据与正文，目标范围内不一致的记录会使本次读取失败。
type Checkpointer struct {
	db      *dbsql.DB
	dialect Dialect
	table   string
	chunks  bool
}

// CheckpointerOption 配置 Checkpointer.
type CheckpointerOption func(*Checkpointer)

// WithCheckpointerTable 自定义表名 (默认 `crew_checkpoint`).
func WithCheckpointerTable(name string) CheckpointerOption {
	return func(c *Checkpointer) { c.table = name }
}

// NewCheckpointer 创建 SQL Checkpointer.
//
// **panic on invalid table name** (audit iter-4 视角 2 M3): WithCheckpointerTable
// 传非法 identifier 时 panic — 业务 init 时 fail-fast 防 SQL injection.
func NewCheckpointer(db *dbsql.DB, dialect Dialect, opts ...CheckpointerOption) *Checkpointer {
	// SQLite 的值和非空指针使用相同的建表、分块及租约协议。
	if sqlite, ok := dialect.(*SQLite); ok {
		if sqlite == nil {
			panic("crew-go/sql: nil SQLite dialect")
		}
		dialect = *sqlite
	}
	c := &Checkpointer{
		db:      db,
		dialect: dialect,
		table:   DefaultCheckpointTable,
	}
	for _, opt := range opts {
		opt(c)
	}
	if err := validateTableName(c.table); err != nil {
		panic("crew-go/sql NewCheckpointer: " + err.Error())
	}
	if c.chunks {
		if _, ok := dialect.(SQLite); !ok {
			panic("crew-go/sql: checkpoint chunks require SQLite")
		}
	}
	return c
}

// ── compose_v2.Checkpointer interface 实现 ──

// SaveNS 实现 compose_v2.Checkpointer.SaveNS.
//
// 在保存的副本中填写 ID、NS 和缺省 ParentNS。SQLite 拒绝不能用 UTF-8 原样保存的身份字段。
//
// # GraphID 冲突
//
// SaveNS 和 [Checkpointer.ClaimResume] 都在各自事务中写入正文和 graph_id 列。Run / Resume
// 读取正文中的 GraphID，SaveNS 用列值判断冲突。原值与新值均非空且不同时返回
// [compose_v2.ErrGraphIDConflict] 并保留原档。允许替换时，空 GraphID 也会覆盖原值。
//
// 判定与写入使用同一事务，先锁定再判断。
//  1. 空槽插入占位行。SQLite 通过条件插入取得写锁，已有槽不触发插入。
//     其他方言在 READ COMMITTED 下由 [Dialect.UpsertSuffix] 对冲突行加锁。
//  2. 读取这一行的 graph_id，冲突就回滚。
//  3. 替换整行。SQLite 在提交前核对主行，分块存储还会逐块复核同槽正文。
//
// 在空槽上并发写入两个不同的非空 GraphID，若无锁超时等数据库错误，只有一个能成功。
// 冲突判定只读已锁定的 graph_id。SQLite 拒绝该列的非 TEXT 或有损编码，
// 并用 RowsAffected 检查必要的写入是否执行。
// MySQL 对相同值的更新可报告 0 行。
func (c *Checkpointer) SaveNS(ctx context.Context, sessionID, ns string, cp *compose_v2.Checkpoint) error {
	if cp == nil {
		return errors.New("checkpoint is nil")
	}
	if sessionID == "" {
		return errors.New("sessionID is empty")
	}

	saved := *cp
	saved.ID, saved.NS = sessionID, ns
	if saved.ParentNS == "" {
		saved.ParentNS = compose_v2.ParentNS(ns)
	}
	if err := c.checkSQLiteKeys(ctx, c.db, sessionID, ns, saved.ParentNS, saved.GraphID); err != nil {
		return err
	}
	payload, err := c.marshalCheckpoint(&saved)
	if err != nil {
		return fmt.Errorf("sql cp SaveNS marshal: %w", err)
	}

	// 事务自己声明 READ COMMITTED，不随库的默认隔离级别：判定靠「锁住这一行之后读到的是最新提交的那一版」，而
	// 快照建在事务第一条语句的隔离级别（PG 的 REPEATABLE READ / SERIALIZABLE）下，已有的行被并发改过时第 1 步就
	// 报串行化失败（40001）——那不是 ErrGraphIDConflict，出口记账会把它当成「档没写成」去清这一层，清掉的是赢家
	// 那份（真 PG 实测：默认隔离级别设成可重复读时，已有行上并发 40 轮 39 轮输家报 40001）。
	tx, err := c.db.BeginTx(ctx, &dbsql.TxOptions{Isolation: dbsql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("sql cp SaveNS begin: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			// 回滚出错不改变结论：要返回的错误已经定了，没提交的事务在连接归还或断开时由数据库回滚。
			_ = tx.Rollback()
		}
	}()

	if token := compose_v2.CheckpointTaskLeaseToken(ctx, c.CheckpointTaskLeases(), sessionID); token != "" {
		if err := c.checkTaskLease(ctx, tx, sessionID, token); err != nil {
			return fmt.Errorf("sql cp SaveNS task lease: %w", err)
		}
	}

	if _, err := c.lockCheckpointRow(ctx, tx, sessionID, ns); err != nil {
		return fmt.Errorf("sql cp SaveNS claim row: %w", err)
	}

	ph := c.dialect.Placeholder
	var stored string
	columns := "graph_id"
	fields := []any{&stored}
	_, sqlite := c.dialect.(SQLite)
	var encoding, raw []byte
	if sqlite {
		columns += ", " + sqliteKeyColumns("graph_id")
		fields = append(fields, &encoding, &raw)
	}
	if err := tx.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT %s FROM %s WHERE sid = %s AND ns = %s`, columns, c.table, ph(1), ph(2)),
		sessionID, ns,
	).Scan(fields...); err != nil {
		return fmt.Errorf("sql cp SaveNS read graph_id: %w", err)
	}
	if sqlite && !(sqliteStoredKey{encoding: encoding, raw: raw}).matches(stored) {
		return errors.New("invalid sqlite checkpoint graph identity encoding")
	}
	if stored != "" && saved.GraphID != "" && stored != saved.GraphID {
		return fmt.Errorf("%w: sid=%q ns=%q existing=%q new=%q",
			compose_v2.ErrGraphIDConflict, sessionID, ns, stored, saved.GraphID)
	}

	if err := c.writeCheckpointRow(ctx, tx, sessionID, ns, &saved, payload); err != nil {
		return fmt.Errorf("sql cp SaveNS: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sql cp SaveNS commit: %w", err)
	}
	committed = true
	return nil
}

// JSON 会把非法字节替换为 U+FFFD，导致槽、图和任务身份在落盘后改变。
func (c *Checkpointer) marshalCheckpoint(cp *compose_v2.Checkpoint) ([]byte, error) {
	if _, sqlite := c.dialect.(SQLite); sqlite {
		for _, value := range []string{cp.TaskID, cp.Epoch} {
			if !utf8.ValidString(value) {
				return nil, errors.New("invalid utf-8 in sqlite checkpoint identity")
			}
		}
	}
	return compose_v2.MarshalCheckpoint(cp)
}

func (c *Checkpointer) decodeCheckpoint(sid, ns string, data []byte) (*compose_v2.Checkpoint, error) {
	cp, err := compose_v2.UnmarshalCheckpoint(data)
	if err != nil {
		return nil, err
	}
	if _, sqlite := c.dialect.(SQLite); sqlite && (cp.ID == "" || cp.ID != sid || cp.NS != ns) {
		return nil, errors.New("sqlite checkpoint identity does not match slot")
	}
	return cp, nil
}

// lockCheckpointRow 对目标槽取得写锁。仅 SQLite 返回本事务是否新建了空槽，
// 让领取时能区分自己写入的占位档和已有的损坏档。
func (c *Checkpointer) lockCheckpointRow(ctx context.Context, tx *dbsql.Tx, sessionID, ns string) (bool, error) {
	ph := c.dialect.Placeholder
	_, sqlite := c.dialect.(SQLite)
	claim := fmt.Sprintf("INSERT INTO %s (sid, ns, parent_ns, status, schema_ver, graph_id, created_at, payload)", c.table)
	if sqlite {
		// 单条写语句先取得写锁。已有槽不能走到 BEFORE INSERT，否则触发器
		// 在主键冲突判定前就能改掉待核对的 GraphID 或领取基线。
		claim += fmt.Sprintf(` SELECT ?1, ?2, '', 0, 0, '', 0, '{}'
			WHERE NOT EXISTS (SELECT 1 FROM %s WHERE sid=?1 AND ns=?2)`, c.table)
	} else {
		claim += fmt.Sprintf(" VALUES (%s, %s, '', 0, 0, '', 0, '{}') %s",
			ph(1), ph(2), c.dialect.UpsertSuffix([]string{"sid", "ns"}, []string{"sid"}))
	}
	result, err := tx.ExecContext(ctx, claim, sessionID, ns)
	if err != nil || !sqlite {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (c *Checkpointer) writeCheckpointRow(ctx context.Context, tx *dbsql.Tx, sessionID, ns string, cp *compose_v2.Checkpoint, payload []byte) error {
	var blocks [][]byte
	if c.chunks {
		var err error
		payload, blocks, err = c.stageChunks(ctx, tx, sessionID, ns, payload)
		if err != nil {
			return err
		}
	}
	if _, sqlite := c.dialect.(SQLite); sqlite && len(blocks) == 0 {
		var err error
		payload, err = sqliteCheckpointText(ctx, tx, payload)
		if err != nil {
			return err
		}
	}
	ph := c.dialect.Placeholder
	write := fmt.Sprintf(
		`UPDATE %s SET parent_ns = %s, status = %s, schema_ver = %s, graph_id = %s, created_at = %s, payload = %s
		 WHERE sid = %s AND ns = %s`,
		c.table, ph(1), ph(2), ph(3), ph(4), ph(5), ph(6), ph(7), ph(8),
	)
	args := []any{cp.ParentNS, int(cp.Status), cp.SchemaVer, cp.GraphID, cp.CreatedAt, bindJSON(payload), sessionID, ns}
	if err := c.writeOne(ctx, tx, write, args...); err != nil {
		return err
	}
	if _, sqlite := c.dialect.(SQLite); sqlite {
		return c.verifySQLiteWrite(ctx, tx, sessionID, ns, args, blocks)
	}
	return nil
}

// writeOne 只用于已确定必须命中一行的更新。SQLite 的 RAISE(IGNORE) 不返回错误，
// 即使值不变，普通 UPDATE 也会返回 1。其他方言对相同值更新的计数规则不同。
func (c *Checkpointer) writeOne(ctx context.Context, tx *dbsql.Tx, q string, args ...any) error {
	result, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if _, ok := c.dialect.(SQLite); ok {
		return expectSQLiteChanges(result, 1)
	}
	return nil
}

func expectSQLiteChanges(result dbsql.Result, want int64) error {
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("sqlite checkpoint rows affected: %w", err)
	}
	if n != want {
		return fmt.Errorf("sqlite checkpoint mutation affected %d rows, expected %d", n, want)
	}
	return nil
}

// LoadNS 实现 compose_v2.Checkpointer.LoadNS. 不存在返 (nil, nil).
func (c *Checkpointer) LoadNS(ctx context.Context, sessionID, ns string) (*compose_v2.Checkpoint, error) {
	if err := c.checkSQLiteKeys(ctx, c.db, sessionID, ns); err != nil {
		return nil, err
	}
	return c.loadCheckpoint(ctx, c.db, sessionID, ns)
}

func (c *Checkpointer) loadCheckpoint(ctx context.Context, db checkpointReader, sessionID, ns string) (*compose_v2.Checkpoint, error) {
	if _, sqlite := c.dialect.(SQLite); sqlite {
		q := fmt.Sprintf("SELECT %s FROM %s WHERE %s", c.checkpointColumns(), c.table, c.checkpointSlot())
		slots, err := c.queryNSCheckpoints(ctx, db, "", q, sessionID, ns)
		if err != nil || len(slots) == 0 {
			return nil, err
		}
		return slots[0].Checkpoint, nil
	}
	q := fmt.Sprintf("SELECT payload FROM %s WHERE %s", c.table, c.checkpointSlot())

	var payload []byte
	err := db.QueryRowContext(ctx, q, sessionID, ns).Scan(&payload)
	if errors.Is(err, dbsql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sql cp LoadNS: %w", err)
	}

	cp, err := c.decodeCheckpoint(sessionID, ns, payload)
	if err != nil {
		return nil, fmt.Errorf("sql cp LoadNS unmarshal: %w", err)
	}
	return cp, nil
}

// ExistsNS 实现 compose_v2.Checkpointer.ExistsNS.
func (c *Checkpointer) ExistsNS(ctx context.Context, sessionID, ns string) (bool, error) {
	if err := c.checkSQLiteKeys(ctx, c.db, sessionID, ns); err != nil {
		return false, err
	}
	q := fmt.Sprintf("SELECT 1 FROM %s WHERE %s LIMIT 1", c.table, c.checkpointSlot())

	var one int
	err := c.db.QueryRowContext(ctx, q, sessionID, ns).Scan(&one)
	if errors.Is(err, dbsql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("sql cp ExistsNS: %w", err)
	}
	return true, nil
}

// DeleteSubtree 实现 compose_v2.Checkpointer.DeleteSubtree.
//
// **协议** (跟 InMemoryCheckpointer.DeleteSubtree 一致):
//   - 删 sessionID 下 nsPrefix 这次执行的子树 (nsPrefix 自身 + 经 `/` 往下的后代)
//   - 范围由 [compose_v2.IsNSInSubtree] 定义 — 段级匹配, 不是裸字符前缀; 同一个节点的
//     `#`/`@` 兄弟执行不在内
//   - prefix="" 删整 session
//   - 返删除数量
//
// # 实现：枚举 + 直接调权威判据，**不再有 SQL 复刻**
//
// 无条件删除非空前缀时先枚举本会话的 namespace。条件删除还会读取目标范围内的
// 快照并核对预期。两者都用 [compose_v2.IsNSInSubtree] 筛选，再按键分批精确删除。
//
// **为什么不再用 LIKE**：把「是不是子树」翻译成 LIKE 模式，等于让判据在一门**会解释
// 输入**的语言里再活一份。这个模块为此付过两次代价，两次都静默：
//   - 分隔符集漏了一种（`@` 重访实例段）⟹ 那种段的 cp 残留，挂起的 HITL 档下次同
//     sid 跑还会被 auto-load 捡起；
//   - 前缀里的 `_` / `%` 被当成通配符 ⟹ `LIKE 'round_1/%'` 连 `roundX1/child` 一起
//     删——而 `round_%d` 正是 LoopAgent 自己生成的 ns 段。
//
// 换成枚举之后，判据只剩权威函数那一份：将来加第四种段分隔符，**backend 一行都不用改**。
//
// # 删除的原子性
//
// SQLite、持有租约或带删除条件的调用在同一事务内核对和删除子树。删除失败时回滚并返回 0。
// 其余直接调用在非空前缀下有两处并发边界。
//
//  1. **SELECT 与 DELETE 之间有窗口**：期间新插入的、本该属于这棵子树的 ns 会逃过删除。
//  2. **分批提交**：子树超过 [deleteSubtreeBatchSize] 时拆成多条 DELETE，
//     中途某批失败返回的是「**已删的条数** + 那个错」（实测：批 1 删 500 成功、批 2 失败
//     ⟹ 返 `(500, err)`），子树被删掉一半。
//
// 无条件删除整个会话时，一条 DELETE 就能删除主行。SQLite 在所有删除及触发器执行完后
// 复查目标范围内的主行和分块。后续批次写回早先删除的槽时，整笔事务回滚。
// 调用方清理范围见 [compose_v2.Checkpointer]。
func (c *Checkpointer) DeleteSubtree(ctx context.Context, sessionID, nsPrefix string, condition ...compose_v2.CheckpointDeleteCondition) (int32, error) {
	if len(condition) > 1 {
		return 0, fmt.Errorf("expected at most one checkpoint delete condition")
	}
	if err := c.checkSQLiteKeys(ctx, c.db, sessionID, nsPrefix); err != nil {
		return 0, err
	}
	token := compose_v2.CheckpointTaskLeaseToken(ctx, c.CheckpointTaskLeases(), sessionID)
	_, sqlite := c.dialect.(SQLite)
	if token == "" && len(condition) == 0 && !sqlite {
		return c.deleteSubtree(ctx, c.db, sessionID, nsPrefix)
	}
	tx, err := c.db.BeginTx(ctx, &dbsql.TxOptions{Isolation: dbsql.LevelReadCommitted})
	if err != nil {
		return 0, fmt.Errorf("sql cp DeleteSubtree begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // 已提交时无操作，否则回滚。
	if token != "" {
		if err := c.checkTaskLease(ctx, tx, sessionID, token); err != nil {
			return 0, fmt.Errorf("sql cp DeleteSubtree task lease: %w", err)
		}
	}
	var deleted int32
	if len(condition) == 1 {
		deleted, err = c.deleteSubtreeConditionally(ctx, tx, sessionID, nsPrefix, condition[0])
	} else {
		deleted, err = c.deleteSubtree(ctx, tx, sessionID, nsPrefix)
	}
	if err != nil {
		return 0, err // 事务回滚全部删除。
	}
	// 按键分批删除后统一核对整棵子树。无条件整会话删除走单条语句，已在删除处核对。
	if sqlite && (nsPrefix != "" || len(condition) == 1) {
		if err := c.checkSQLiteSubtreeDeleted(ctx, tx, sessionID, nsPrefix); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("sql cp DeleteSubtree commit: %w", err)
	}
	return deleted, nil
}

func (c *Checkpointer) deleteSubtreeConditionally(ctx context.Context, tx *dbsql.Tx, sid, prefix string, condition compose_v2.CheckpointDeleteCondition) (int32, error) {
	ph := c.dialect.Placeholder(1)
	query := fmt.Sprintf("SELECT %s FROM %s WHERE sid = %s", c.checkpointColumns(), c.table, ph)
	// 核对与行锁使用同一批结果。只删核对过的精确键。
	switch c.dialect.(type) {
	case SQLite:
		// SQLite 在执行写语句时取得写锁，零行更新也生效。不能改写兄弟行或触发其业务钩子。
		lock := fmt.Sprintf("UPDATE %s SET status = status WHERE 0", c.table)
		if _, err := tx.ExecContext(ctx, lock); err != nil {
			return 0, fmt.Errorf("sql checkpoint delete lock: %w", err)
		}
	default:
		query += " FOR UPDATE"
	}
	current, err := c.queryNSCheckpoints(ctx, tx, prefix, query, sid)
	if err != nil {
		return 0, err
	}
	if err := compose_v2.CheckCheckpointDeleteCondition(current, condition); err != nil {
		return 0, err
	}
	victims := make([]string, len(current))
	for i, slot := range current {
		victims[i] = slot.NS
	}
	return c.deleteNS(ctx, tx, sid, victims)
}

type checkpointQueryer interface {
	ExecContext(context.Context, string, ...any) (dbsql.Result, error)
	QueryContext(context.Context, string, ...any) (*dbsql.Rows, error)
}

func (c *Checkpointer) deleteSubtree(ctx context.Context, db checkpointQueryer, sessionID, nsPrefix string) (int32, error) {
	ph := c.dialect.Placeholder

	// 空前缀直接删除整个 session，无需枚举。
	if nsPrefix == "" {
		where := fmt.Sprintf(" WHERE sid = %s", ph(1))
		result, err := c.deleteCheckpointRows(ctx, db, where, sessionID)
		if err != nil {
			return 0, fmt.Errorf("sql cp DeleteSubtree: %w", err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("sql cp DeleteSubtree RowsAffected: %w", err)
		}
		return int32(n), nil
	}

	// 1. 枚举本 session 的全部 ns。`sid` 是主键前缀（PRIMARY KEY (sid, ns)），
	//    这一步走索引、只回一列短字符串。
	listQ := fmt.Sprintf(`SELECT ns FROM %s WHERE sid = %s`, c.table, ph(1))
	rows, err := db.QueryContext(ctx, listQ, sessionID)
	if err != nil {
		return 0, fmt.Errorf("sql cp DeleteSubtree list: %w", err)
	}
	var victims []string
	for rows.Next() {
		var ns string
		if err := rows.Scan(&ns); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("sql cp DeleteSubtree scan: %w", err)
		}
		// 2. **判据直接调权威函数**，不再有 SQL 复刻。
		if compose_v2.IsNSInSubtree(nsPrefix, ns) {
			victims = append(victims, ns)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, fmt.Errorf("sql cp DeleteSubtree rows: %w", err)
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("sql cp DeleteSubtree close: %w", err)
	}
	if len(victims) == 0 {
		return 0, nil
	}
	return c.deleteNS(ctx, db, sessionID, victims)
}

func (c *Checkpointer) deleteNS(ctx context.Context, db checkpointQueryer, sessionID string, victims []string) (int32, error) {
	ph := c.dialect.Placeholder
	// 3. 按 ns 精确删。分批是必需的：PG 的参数上限是 65535，MySQL 受
	//    max_allowed_packet 约束——一个 session 的 ns 数虽小，但没有硬上界。
	var total int64
	for start := 0; start < len(victims); start += deleteSubtreeBatchSize {
		end := start + deleteSubtreeBatchSize
		if end > len(victims) {
			end = len(victims)
		}
		batch := victims[start:end]
		args := make([]any, 0, len(batch)+1)
		args = append(args, sessionID)
		marks := make([]string, len(batch))
		for i, ns := range batch {
			marks[i] = ph(i + 2) // ph(1) 是 sid
			args = append(args, ns)
		}
		q := fmt.Sprintf(`DELETE FROM %s WHERE sid = %s AND ns IN (%s)`, c.table, ph(1), strings.Join(marks, ", "))
		result, err := db.ExecContext(ctx, q, args...)
		if err != nil {
			return int32(total), fmt.Errorf("sql cp DeleteSubtree: %w", err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return int32(total), fmt.Errorf("sql cp DeleteSubtree RowsAffected: %w", err)
		}
		total += n
	}
	return int32(total), nil
}

// 编译期 interface 实现检查.
var _ compose_v2.Checkpointer = (*Checkpointer)(nil)

type checkpointReader interface {
	checkpointQueryer
	QueryRowContext(context.Context, string, ...any) *dbsql.Row
}

// 点查和存在性判断共用精确寻址，不能由自管表的 NOCASE 把其他槽当作目标。
func (c *Checkpointer) checkpointSlot() string {
	if _, sqlite := c.dialect.(SQLite); sqlite {
		return "sid = ? COLLATE BINARY AND ns = ? COLLATE BINARY"
	}
	ph := c.dialect.Placeholder
	return "sid = " + ph(1) + " AND ns = " + ph(2)
}

// SQLite 在同一快照取出主行的元数据列和原始键，不能另发查询核对。
// 返回整数表达式，避免驱动按自管表的列声明把纳秒整数自动解析为时间。
func (c *Checkpointer) checkpointColumns() string {
	if _, sqlite := c.dialect.(SQLite); sqlite {
		return `ns, CASE WHEN typeof(payload)='text' THEN payload END, graph_id, parent_ns,
			CASE WHEN typeof(status)='integer' THEN status END,
			CASE WHEN typeof(schema_ver)='integer' THEN schema_ver END,
			CASE WHEN typeof(created_at)='integer' THEN created_at END, ` +
			sqliteKeyColumns("ns") + ", " + sqliteKeyColumns("graph_id") + ", " + sqliteKeyColumns("parent_ns")
	}
	return "ns, payload"
}

// queryNSCheckpoints 的查询均以 sid 为第一个参数，列由 checkpointColumns 指定。
func (c *Checkpointer) queryNSCheckpoints(ctx context.Context, db checkpointQueryer, prefix, q, sid string, rest ...any) ([]compose_v2.NSCheckpoint, error) {
	args := append([]any{sid}, rest...)
	if _, sqlite := c.dialect.(SQLite); sqlite {
		return c.querySQLiteCheckpoints(ctx, db, prefix, q, sid, args...)
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sql cp query: %w", err)
	}
	defer rows.Close()

	result := []compose_v2.NSCheckpoint{}
	for rows.Next() {
		var (
			ns      string
			payload []byte
		)
		if err := rows.Scan(&ns, &payload); err != nil {
			return nil, fmt.Errorf("sql cp scan: %w", err)
		}
		if !compose_v2.IsNSInSubtree(prefix, ns) {
			continue
		}
		cp, err := c.decodeCheckpoint(sid, ns, payload)
		if err != nil {
			return nil, fmt.Errorf("sql cp unmarshal: %w", err)
		}
		result = append(result, compose_v2.NSCheckpoint{NS: ns, Checkpoint: cp})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sql cp rows: %w", err)
	}
	return result, nil
}

// 辅助: 用于 SQL IN 子句拼装
func placeholders(d Dialect, start, n int) string {
	if n == 0 {
		return ""
	}
	parts := make([]string, n)
	for i := 0; i < n; i++ {
		parts[i] = d.Placeholder(start + i)
	}
	return strings.Join(parts, ", ")
}

// deleteSubtreeBatchSize 是 [Checkpointer.DeleteSubtree] 每条 DELETE 的 ns 上限。
//
// PG 的绑定参数上限是 65535、MySQL 受 max_allowed_packet 约束。一个 session 的 ns
// 数量 = 编排嵌套深度 × 分支数，实际是几十到几百量级，通常一批就够；分批只是为了
// 让「没有硬上界」这件事不变成运行时报错。
const deleteSubtreeBatchSize = 500
