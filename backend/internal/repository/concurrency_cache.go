package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// 并发控制缓存常量定义
//
// 性能优化说明：
// 原实现使用 SCAN 命令遍历独立的槽位键（concurrency:account:{id}:{requestID}），
// 在高并发场景下 SCAN 需要多次往返，且遍历大量键时性能下降明显。
//
// 新实现改用 Redis 有序集合（Sorted Set）：
// 1. 每个账号/用户只有一个键，成员为 requestID，分数为时间戳
// 2. 使用 ZCARD 原子获取并发数，时间复杂度 O(1)
// 3. 使用 ZREMRANGEBYSCORE 清理过期槽位，避免手动管理 TTL
// 4. 单次 Redis 调用完成计数，减少网络往返
const (
	// 并发槽位键前缀（有序集合）
	// 格式: concurrency:account:{accountID}
	accountSlotKeyPrefix = "concurrency:account:"
	// Child slots use an account hash tag so every proxy key and the tie cursor
	// share one Redis Cluster slot.
	accountProxySlotKeyPrefix     = "concurrency:account-proxy:"
	accountProxyAdaptiveKeyPrefix = "concurrency:account-proxy-adaptive:"
	// 格式: concurrency:user:{userID}
	userSlotKeyPrefix = "concurrency:user:"
	// 格式: concurrency:api_key:{apiKeyID}
	apiKeySlotKeyPrefix = "concurrency:api_key:"
	// Group ingress requests mirror accepted user/API-key slots. Unlike the
	// selected-account leases below, they include requests waiting for an
	// account and therefore reconcile with per-user current concurrency.
	groupRequestSlotKeyPrefix     = "concurrency:group-request:"
	groupRequestSlotMemberVersion = "v1"
	// Stats-only group leases identify the actual API-key group used by a
	// request. A short TTL plus service-side refresh prevents stale capacity
	// badges without changing real account concurrency enforcement.
	groupSlotKeyPrefix     = "concurrency:group:"
	groupSlotMemberVersion = "v1"
	groupSlotTTLSeconds    = 75
	// Per-user group account leases drive the administrator's runtime view of
	// which user is currently using which selected account. They are stats-only
	// and never participate in the actual account/user concurrency limit.
	// Request members use the same structured v1 account/request format as the
	// group lease. A short-lived group index avoids any Redis SCAN for reads.
	userGroupAccountSlotKeyPrefix        = "concurrency:user-group-account:"
	userGroupAccountActiveUsersKeyPrefix = "concurrency:user-group-account:group:"
	userGroupAccountActiveUsersKeySuffix = ":active_users"
	liveAccountSlotKeyPrefix             = "concurrency:live:account:"
	liveUserSlotKeyPrefix                = "concurrency:live:user:"
	liveAPIKeySlotKeyPrefix              = "concurrency:live:api_key:"
	// API-key-scoped client WebSocket ingress leases use a shorter TTL than
	// ordinary request slots, because idle ingress sessions do not hold a turn slot.
	openAIWSIngressLeaseKeyPrefix  = "concurrency:openai_ws_ingress:api_key:"
	openAIWSIngressLeaseTTLSeconds = 60
	liveLeaseTTLSeconds            = 60
	// 等待队列计数器格式: concurrency:wait:{userID}
	waitQueueKeyPrefix = "concurrency:wait:"
	// 账号级等待队列计数器格式: wait:account:{accountID}
	accountWaitKeyPrefix = "wait:account:"

	// 默认槽位过期时间（分钟），可通过配置覆盖
	defaultSlotTTLMinutes = 15

	// 活跃索引用来替代后台任务全量 SCAN 槽位键。
	// member 是账号/用户 ID，score 是“预计仍需关注到”的 Redis Unix 秒时间戳。
	accountActiveIndexKey = "concurrency:account:active_index" // ZSET member=accountID, score=expireAtUnixSeconds
	userActiveIndexKey    = "concurrency:user:active_index"    // ZSET member=userID, score=expireAtUnixSeconds

	// 后台清理只按批处理索引候选，避免单次任务占用 Redis 太久。
	activeIndexCleanupBatchSize  = 1000
	activeIndexPipelineChunkSize = 500
)

var (
	// acquireScript 使用有序集合计数并在未达上限时添加槽位
	// 使用 Redis TIME 命令获取服务器时间，避免多实例时钟不同步问题
	// KEYS[1] = 普通槽位键，KEYS[2] = 对应 Live 槽位键
	// ARGV[1] = maxConcurrency
	// ARGV[2] = TTL（秒）
	// ARGV[3] = requestID
	// 返回 {是否成功, Redis 当前秒}，Go 侧复用同一时间源写活跃索引，省去额外 TIME 往返。
	acquireScript = redis.NewScript(`
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local key = KEYS[1]
		local liveKey = KEYS[2]
		local maxConcurrency = tonumber(ARGV[1])
		local ttl = tonumber(ARGV[2])
		local requestID = ARGV[3]

		-- 使用 Redis 服务器时间，确保多实例时钟一致
		local timeResult = redis.call('TIME')
		local now = tonumber(timeResult[1])
		local expireBefore = now - ttl

		-- 清理过期槽位
		redis.call('ZREMRANGEBYSCORE', key, '-inf', expireBefore)
		redis.call('ZREMRANGEBYSCORE', liveKey, '-inf', now - 60)

		-- 检查是否已存在（支持重试场景刷新时间戳）
		local exists = redis.call('ZSCORE', key, requestID)
		if exists ~= false then
			redis.call('ZADD', key, now, requestID)
			redis.call('EXPIRE', key, ttl)
			return {1, now}
		end

		-- 检查是否达到并发上限
		local count = redis.call('ZCARD', key) + redis.call('ZCARD', liveKey)
		if count < maxConcurrency then
			redis.call('ZADD', key, now, requestID)
			redis.call('EXPIRE', key, ttl)
			return {1, now}
		end

		return {0, now}
	`)

	acquireAccountProxyScript = redis.NewScript(`
		redis.replicate_commands()
		local proxyCount = #KEYS - 1
		local cursorKey = KEYS[#KEYS]
		local ttl = tonumber(ARGV[1])
		local requestID = ARGV[2]
		local now = tonumber(redis.call('TIME')[1])
		local expireBefore = now - ttl
		local bestCurrent = nil
		local bestMax = nil
		local tied = {}

		local bestPriority = nil
		for i = 1, proxyCount do
			local argIndex = 3 + (i - 1) * 3
			local maxConcurrency = tonumber(ARGV[argIndex])
			local routePriority = tonumber(ARGV[argIndex + 1]) or 0
			local proxyID = tonumber(ARGV[argIndex + 2])
			redis.call('ZREMRANGEBYSCORE', KEYS[i], '-inf', expireBefore)
			local current = redis.call('ZCARD', KEYS[i])
			if maxConcurrency ~= nil and maxConcurrency > 0 and current < maxConcurrency then
				if bestPriority == nil or (routePriority > 0 and (bestPriority == 0 or routePriority < bestPriority)) then
					bestPriority = routePriority
					bestCurrent = current
					bestMax = maxConcurrency
					tied = {{keyIndex = i, proxyID = proxyID}}
				elseif routePriority == bestPriority and current * bestMax < bestCurrent * maxConcurrency then
					bestCurrent = current
					bestMax = maxConcurrency
					tied = {{keyIndex = i, proxyID = proxyID}}
				elseif routePriority == bestPriority and current * bestMax == bestCurrent * maxConcurrency then
					table.insert(tied, {keyIndex = i, proxyID = proxyID})
				end
			end
		end

		if #tied == 0 then
			return {0, now}
		end
		local cursor = tonumber(redis.call('GET', cursorKey)) or 0
		local selected = tied[(cursor % #tied) + 1]
		redis.call('SET', cursorKey, tostring(cursor + 1), 'EX', ttl)
		redis.call('ZADD', KEYS[selected.keyIndex], now, requestID)
		redis.call('EXPIRE', KEYS[selected.keyIndex], ttl)
		return {selected.proxyID, now}
	`)

	recordAccountProxyAdaptiveOutcomeScript = redis.NewScript(`
		local key = KEYS[1]
		local success = tonumber(ARGV[1])
		local transientFailure = tonumber(ARGV[2])
		local modelKnown = tonumber(ARGV[3])
		local modelExact = tonumber(ARGV[4])
		local ttft = tonumber(ARGV[5])
		local ttl = tonumber(ARGV[6])
		local now = tonumber(redis.call('TIME')[1])
		local alpha = 0.25
		local oldErrorRate = tonumber(redis.call('HGET', key, 'recent_error_rate')) or 0
		local errorSample = 0
		if transientFailure == 1 then errorSample = 1 end
		redis.call('HSET', key, 'recent_error_rate', oldErrorRate + alpha * (errorSample - oldErrorRate))
		if success == 1 then redis.call('HINCRBY', key, 'successes', 1) end
		if transientFailure == 1 then redis.call('HINCRBY', key, 'transient_errors', 1) end
		if modelKnown == 1 then
			local oldModelScore = tonumber(redis.call('HGET', key, 'recent_model_score')) or 0
			local modelSample = -1
			if modelExact == 1 then
				modelSample = 1
				redis.call('HINCRBY', key, 'exact_models', 1)
			else
				redis.call('HINCRBY', key, 'mismatched_models', 1)
			end
			redis.call('HSET', key, 'recent_model_score', oldModelScore + alpha * (modelSample - oldModelScore), 'last_model_known', 1)
		end
		if ttft ~= nil and ttft >= 0 then
			local oldMean = tonumber(redis.call('HGET', key, 'ewma_ttft_ms'))
			local oldVariance = tonumber(redis.call('HGET', key, 'ewma_ttft_variance')) or 0
			if oldMean == nil then
				redis.call('HSET', key, 'ewma_ttft_ms', ttft, 'ewma_ttft_variance', 0)
			else
				local delta = ttft - oldMean
				local newMean = oldMean + alpha * delta
				local newVariance = (1 - alpha) * (oldVariance + alpha * delta * delta)
				redis.call('HSET', key, 'ewma_ttft_ms', newMean, 'ewma_ttft_variance', newVariance)
			end
		end
		redis.call('HSET', key, 'last_observed_at', now)
		redis.call('EXPIRE', key, ttl)
		return 1
	`)

	// getCountScript 统计有序集合中的槽位数量并清理过期条目
	// 使用 Redis TIME 命令获取服务器时间
	// KEYS[1] = 普通槽位键，KEYS[2] = 对应 Live 槽位键
	// ARGV[1] = TTL（秒）
	getCountScript = redis.NewScript(`
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local key = KEYS[1]
		local liveKey = KEYS[2]
		local ttl = tonumber(ARGV[1])

		-- 使用 Redis 服务器时间
		local timeResult = redis.call('TIME')
		local now = tonumber(timeResult[1])
		local expireBefore = now - ttl

		redis.call('ZREMRANGEBYSCORE', key, '-inf', expireBefore)
		redis.call('ZREMRANGEBYSCORE', liveKey, '-inf', now - 60)
		return redis.call('ZCARD', key) + redis.call('ZCARD', liveKey)
	`)

	acquireLiveLeaseScript = redis.NewScript(`
		redis.replicate_commands()
		local accountRegular = KEYS[1]
		local accountLive = KEYS[2]
		local userRegular = KEYS[3]
		local userLive = KEYS[4]
		local apiLive = KEYS[5]
		local accountMax = tonumber(ARGV[1])
		local userMax = tonumber(ARGV[2])
		local ttl = tonumber(ARGV[3])
		local leaseID = ARGV[4]
		local replacing = tonumber(ARGV[5])
		local now = tonumber(redis.call('TIME')[1])
		local liveExpireBefore = now - ttl
		redis.call('ZREMRANGEBYSCORE', accountLive, '-inf', liveExpireBefore)
		redis.call('ZREMRANGEBYSCORE', userLive, '-inf', liveExpireBefore)
		redis.call('ZREMRANGEBYSCORE', apiLive, '-inf', liveExpireBefore)
		if redis.call('ZSCORE', accountLive, leaseID) ~= false then
			return 1
		end
		local accountCount = redis.call('ZCARD', accountRegular) + redis.call('ZCARD', accountLive)
		local userCount = redis.call('ZCARD', userRegular) + redis.call('ZCARD', userLive)
		local allowance = 0
		if replacing == 1 then allowance = 1 end
		if accountMax > 0 and accountCount >= accountMax + allowance then return 0 end
		if userMax > 0 and userCount >= userMax + allowance then return 0 end
		redis.call('ZADD', accountLive, now, leaseID)
		redis.call('ZADD', userLive, now, leaseID)
		redis.call('ZADD', apiLive, now, leaseID)
		redis.call('EXPIRE', accountLive, ttl)
		redis.call('EXPIRE', userLive, ttl)
		redis.call('EXPIRE', apiLive, ttl)
		return 1
	`)

	refreshLiveLeaseScript = redis.NewScript(`
		redis.replicate_commands()
		local ttl = tonumber(ARGV[1])
		local leaseID = ARGV[2]
		local now = tonumber(redis.call('TIME')[1])
		local expireBefore = now - ttl
		for _, key in ipairs(KEYS) do
			redis.call('ZREMRANGEBYSCORE', key, '-inf', expireBefore)
			if redis.call('ZSCORE', key, leaseID) == false then return 0 end
		end
		for _, key in ipairs(KEYS) do
			redis.call('ZADD', key, now, leaseID)
			redis.call('EXPIRE', key, ttl)
		end
		return 1
	`)

	// trackSlotScript 记录 stats-only 槽位，不做并发上限判断。
	// KEYS[1] = 有序集合键
	// ARGV[1] = TTL（秒）
	// ARGV[2] = requestID
	trackSlotScript = redis.NewScript(`
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local key = KEYS[1]
		local ttl = tonumber(ARGV[1])
		local requestID = ARGV[2]

		local timeResult = redis.call('TIME')
		local now = tonumber(timeResult[1])
		local expireBefore = now - ttl

		redis.call('ZREMRANGEBYSCORE', key, '-inf', expireBefore)
		redis.call('ZADD', key, now, requestID)
		redis.call('EXPIRE', key, ttl)
		return 1
	`)

	// Return one Redis-time-based group member snapshot after removing stale
	// entries. The first item is the Unix timestamp; the rest are members.
	groupAccountSnapshotScript = redis.NewScript(`
		redis.replicate_commands()
		local key = KEYS[1]
		local ttl = tonumber(ARGV[1])
		local now = tonumber(redis.call('TIME')[1])
		redis.call('ZREMRANGEBYSCORE', key, '-inf', now - ttl)
		local members = redis.call('ZRANGE', key, 0, -1)
		table.insert(members, 1, tostring(now))
		return members
	`)

	// acquireOpenAIWSIngressLeaseScript atomically reaps crashed members and
	// acquires or refreshes one API-key-scoped ingress lease using Redis TIME.
	acquireOpenAIWSIngressLeaseScript = redis.NewScript(`
		redis.replicate_commands()
		local key = KEYS[1]
		local maxConnections = tonumber(ARGV[1])
		local ttl = tonumber(ARGV[2])
		local leaseID = ARGV[3]
		local now = tonumber(redis.call('TIME')[1])
		local expireBefore = now - ttl
		redis.call('ZREMRANGEBYSCORE', key, '-inf', expireBefore)
		if redis.call('ZSCORE', key, leaseID) ~= false then
			redis.call('ZADD', key, now, leaseID)
			redis.call('EXPIRE', key, ttl)
			return 1
		end
		if redis.call('ZCARD', key) < maxConnections then
			redis.call('ZADD', key, now, leaseID)
			redis.call('EXPIRE', key, ttl)
			return 1
		end
		return 0
	`)

	// refreshOpenAIWSIngressLeaseScript does not recreate a missing member: a
	// process that lost its lease must terminate its local WebSocket instead of
	// silently continuing beyond the distributed cap.
	refreshOpenAIWSIngressLeaseScript = redis.NewScript(`
		redis.replicate_commands()
		local key = KEYS[1]
		local ttl = tonumber(ARGV[1])
		local leaseID = ARGV[2]
		local now = tonumber(redis.call('TIME')[1])
		local expireBefore = now - ttl
		redis.call('ZREMRANGEBYSCORE', key, '-inf', expireBefore)
		if redis.call('ZSCORE', key, leaseID) == false then
			return 0
		end
		redis.call('ZADD', key, now, leaseID)
		redis.call('EXPIRE', key, ttl)
		return 1
	`)

	// incrementWaitScript - refreshes TTL on each increment to keep queue depth accurate
	// KEYS[1] = wait queue key
	// ARGV[1] = maxWait
	// ARGV[2] = TTL in seconds
	// 返回 {是否成功, Redis 当前秒}，供 Go 侧免额外 TIME 往返写活跃索引。
	incrementWaitScript = redis.NewScript(`
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local current = redis.call('GET', KEYS[1])
		if current == false then
			current = 0
		else
			current = tonumber(current)
		end
		local now = tonumber(redis.call('TIME')[1])

		if current >= tonumber(ARGV[1]) then
			return {0, now}
		end

		redis.call('INCR', KEYS[1])

		-- Refresh TTL so long-running traffic doesn't expire active queue counters.
		redis.call('EXPIRE', KEYS[1], ARGV[2])

		return {1, now}
	`)

	// incrementAccountWaitScript - account-level wait queue count (refresh TTL on each increment)
	// 返回值同 incrementWaitScript：{是否成功, Redis 当前秒}。
	incrementAccountWaitScript = redis.NewScript(`
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local current = redis.call('GET', KEYS[1])
		if current == false then
			current = 0
		else
			current = tonumber(current)
		end
		local now = tonumber(redis.call('TIME')[1])

		if current >= tonumber(ARGV[1]) then
			return {0, now}
		end

		redis.call('INCR', KEYS[1])

		-- Refresh TTL so long-running traffic doesn't expire active queue counters.
		redis.call('EXPIRE', KEYS[1], ARGV[2])

		return {1, now}
	`)

	// decrementWaitScript - same as before
	decrementWaitScript = redis.NewScript(`
			local current = redis.call('GET', KEYS[1])
			if current ~= false and tonumber(current) > 0 then
				redis.call('DECR', KEYS[1])
			end
			return 1
		`)

	// cleanupExpiredSlotsScript 清理单个账号/用户有序集合中过期槽位
	// KEYS[1] = 有序集合键
	// ARGV[1] = TTL（秒）
	cleanupExpiredSlotsScript = redis.NewScript(`
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local key = KEYS[1]
		local ttl = tonumber(ARGV[1])
		local timeResult = redis.call('TIME')
		local now = tonumber(timeResult[1])
		local expireBefore = now - ttl
		redis.call('ZREMRANGEBYSCORE', key, '-inf', expireBefore)
		if redis.call('ZCARD', key) == 0 then
			redis.call('DEL', key)
		else
			redis.call('EXPIRE', key, ttl)
		end
		return 1
	`)
)

type concurrencyCache struct {
	rdb                 *redis.Client
	slotTTLSeconds      int // 槽位过期时间（秒）
	waitQueueTTLSeconds int // 等待队列过期时间（秒）
}

// NewConcurrencyCache 创建并发控制缓存
// slotTTLMinutes: 槽位过期时间（分钟），0 或负数使用默认值 15 分钟
// waitQueueTTLSeconds: 等待队列过期时间（秒），0 或负数使用 slot TTL
func NewConcurrencyCache(rdb *redis.Client, slotTTLMinutes int, waitQueueTTLSeconds int) service.ConcurrencyCache {
	if slotTTLMinutes <= 0 {
		slotTTLMinutes = defaultSlotTTLMinutes
	}
	if waitQueueTTLSeconds <= 0 {
		waitQueueTTLSeconds = slotTTLMinutes * 60
	}
	return &concurrencyCache{
		rdb:                 rdb,
		slotTTLSeconds:      slotTTLMinutes * 60,
		waitQueueTTLSeconds: waitQueueTTLSeconds,
	}
}

// Helper functions for key generation
func accountSlotKey(accountID int64) string {
	return fmt.Sprintf("%s%d", accountSlotKeyPrefix, accountID)
}

func accountProxySlotKey(accountID, proxyID int64) string {
	return fmt.Sprintf("%s{%d}:%d", accountProxySlotKeyPrefix, accountID, proxyID)
}

func accountProxyCursorKey(accountID int64) string {
	return fmt.Sprintf("%s{%d}:cursor", accountProxySlotKeyPrefix, accountID)
}

func userSlotKey(userID int64) string {
	return fmt.Sprintf("%s%d", userSlotKeyPrefix, userID)
}

func apiKeySlotKey(apiKeyID int64) string {
	return fmt.Sprintf("%s%d", apiKeySlotKeyPrefix, apiKeyID)
}

func groupSlotKey(groupID int64) string {
	return fmt.Sprintf("%s%d", groupSlotKeyPrefix, groupID)
}

func groupRequestSlotKey(groupID int64) string {
	return fmt.Sprintf("%s%d", groupRequestSlotKeyPrefix, groupID)
}

func userGroupAccountSlotKey(userID, groupID int64) string {
	return fmt.Sprintf("%s%d:%d", userGroupAccountSlotKeyPrefix, userID, groupID)
}

func userGroupAccountActiveUsersKey(groupID int64) string {
	return fmt.Sprintf("%s%d%s", userGroupAccountActiveUsersKeyPrefix, groupID, userGroupAccountActiveUsersKeySuffix)
}

func groupSlotMember(accountID int64, requestID string) string {
	return groupSlotMemberVersion + ":" + strconv.FormatInt(accountID, 10) + ":" + requestID
}

func parseGroupSlotMember(member string) (int64, bool) {
	parts := strings.SplitN(member, ":", 3)
	if len(parts) != 3 || parts[0] != groupSlotMemberVersion || parts[2] == "" {
		return 0, false
	}
	accountID, err := strconv.ParseInt(parts[1], 10, 64)
	return accountID, err == nil && accountID > 0
}

func groupRequestSlotMember(userID int64, requestID string) string {
	return groupRequestSlotMemberVersion + ":" + strconv.FormatInt(userID, 10) + ":" + requestID
}

func parseGroupRequestSlotMember(member string) (int64, bool) {
	parts := strings.SplitN(member, ":", 3)
	if len(parts) != 3 || parts[0] != groupRequestSlotMemberVersion || parts[2] == "" {
		return 0, false
	}
	userID, err := strconv.ParseInt(parts[1], 10, 64)
	return userID, err == nil && userID > 0
}

func liveAccountSlotKey(accountID int64) string {
	return fmt.Sprintf("%s%d", liveAccountSlotKeyPrefix, accountID)
}

func liveUserSlotKey(userID int64) string {
	return fmt.Sprintf("%s%d", liveUserSlotKeyPrefix, userID)
}

func liveAPIKeySlotKey(apiKeyID int64) string {
	return fmt.Sprintf("%s%d", liveAPIKeySlotKeyPrefix, apiKeyID)
}

func openAIWSIngressLeaseKey(apiKeyID int64) string {
	return fmt.Sprintf("%s%d", openAIWSIngressLeaseKeyPrefix, apiKeyID)
}

func waitQueueKey(userID int64) string {
	return fmt.Sprintf("%s%d", waitQueueKeyPrefix, userID)
}

func accountWaitKey(accountID int64) string {
	return fmt.Sprintf("%s%d", accountWaitKeyPrefix, accountID)
}

// redisUnixSeconds 统一使用 Redis 服务器时间，避免多实例本地时钟漂移导致索引提前/延后过期。
func (c *concurrencyCache) redisUnixSeconds(ctx context.Context) (int64, error) {
	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return 0, fmt.Errorf("redis TIME: %w", err)
	}
	return now.Unix(), nil
}

// slotIndexSpec 描述一个活跃索引及其对应的槽位/等待键构造方式。
// 用具名字段避免把 slotKey/waitKey 两个同签名函数按位置传参时写反。
type slotIndexSpec struct {
	indexKey string
	slotKey  func(int64) string
	waitKey  func(int64) string
}

var (
	accountSlotIndex = slotIndexSpec{indexKey: accountActiveIndexKey, slotKey: accountSlotKey, waitKey: accountWaitKey}
	userSlotIndex    = slotIndexSpec{indexKey: userActiveIndexKey, slotKey: userSlotKey, waitKey: waitQueueKey}
)

// touchActiveIndexAt 是写路径上的轻量标记：主操作已成功时，尽力把 ID 放入活跃索引，
// score 为给定的绝对过期时间（Redis Unix 秒）。索引失败不影响并发槽位/等待队列本身，
// 后续释放或清理会再次校正，因此只记日志不上抛。
func (c *concurrencyCache) touchActiveIndexAt(ctx context.Context, indexKey string, id int64, expireAt int64) {
	if c == nil || c.rdb == nil || id <= 0 || expireAt <= 0 {
		return
	}
	if err := c.rdb.ZAdd(ctx, indexKey, redis.Z{
		Score:  float64(expireAt),
		Member: strconv.FormatInt(id, 10),
	}).Err(); err != nil {
		logger.LegacyPrintf("repository.concurrency", "Warning: touch active index %s for %d failed: %v", indexKey, id, err)
	}
}

func (c *concurrencyCache) refreshAccountActiveIndex(ctx context.Context, accountID int64) {
	c.refreshActiveIndex(ctx, accountActiveIndexKey, accountID, accountSlotKey(accountID), accountWaitKey(accountID))
}

func (c *concurrencyCache) refreshUserActiveIndex(ctx context.Context, userID int64) {
	c.refreshActiveIndex(ctx, userActiveIndexKey, userID, userSlotKey(userID), waitQueueKey(userID))
}

// refreshActiveIndex 以 Redis 中的真实槽位/等待数为准重建索引状态。
// 释放槽位、等待计数减少、清理过期成员后都会调用它，防止索引残留。
// 索引维护是 best-effort：失败只记日志，不影响主流程。
func (c *concurrencyCache) refreshActiveIndex(ctx context.Context, indexKey string, id int64, slotKey, waitKey string) {
	if c == nil || c.rdb == nil || id <= 0 {
		return
	}
	now, err := c.redisUnixSeconds(ctx)
	if err != nil {
		logger.LegacyPrintf("repository.concurrency", "Warning: refresh active index %s for %d failed: %v", indexKey, id, err)
		return
	}

	load, err := c.readActiveLoadForKey(ctx, id, slotKey, waitKey, now)
	if err != nil {
		logger.LegacyPrintf("repository.concurrency", "Warning: refresh active index %s for %d failed: %v", indexKey, id, err)
		return
	}
	member := strconv.FormatInt(id, 10)
	if load.slotCount == 0 && load.waitCount <= 0 {
		if err := c.rdb.ZRem(ctx, indexKey, member).Err(); err != nil {
			logger.LegacyPrintf("repository.concurrency", "Warning: remove active index member %s from %s failed: %v", member, indexKey, err)
		}
		return
	}

	ttlSeconds := c.activeIndexTTL(load.slotCount, load.waitCount)
	if ttlSeconds <= 0 {
		return
	}
	c.touchActiveIndexAt(ctx, indexKey, id, now+int64(ttlSeconds))
}

type activeIndexLoad struct {
	id        int64
	member    string
	slotCount int
	waitCount int
}

// activeIndexTTL 取槽位 TTL 与等待队列 TTL 中仍然需要关注的较大值。
// 只要并发槽位或等待计数还有负载，就保留索引；两者都为 0 时调用方会删除索引。
func (c *concurrencyCache) activeIndexTTL(slotCount int, waitCount int) int {
	ttlSeconds := 0
	if slotCount > 0 {
		ttlSeconds = c.slotTTLSeconds
	}
	if waitCount > 0 && c.waitQueueTTLSeconds > ttlSeconds {
		ttlSeconds = c.waitQueueTTLSeconds
	}
	return ttlSeconds
}

// readActiveLoadForKey 读取单个 ID 的当前负载，并顺手清理该槽位集合中的过期成员。
func (c *concurrencyCache) readActiveLoadForKey(ctx context.Context, id int64, slotKey, waitKey string, now int64) (activeIndexLoad, error) {
	cutoffTime := now - int64(c.slotTTLSeconds)
	pipe := c.rdb.Pipeline()
	pipe.ZRemRangeByScore(ctx, slotKey, "-inf", strconv.FormatInt(cutoffTime, 10))
	zcardCmd := pipe.ZCard(ctx, slotKey)
	getCmd := pipe.Get(ctx, waitKey)
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return activeIndexLoad{}, fmt.Errorf("pipeline exec: %w", err)
	}

	waitCount := 0
	if v, err := getCmd.Int(); err == nil && v > 0 {
		waitCount = v
	}
	return activeIndexLoad{
		id:        id,
		member:    strconv.FormatInt(id, 10),
		slotCount: int(zcardCmd.Val()),
		waitCount: waitCount,
	}, nil
}

// readIndexLoads 批量读取索引候选的真实负载（账号/用户通用）。
// 分块 Pipeline 可以减少 Redis 往返，同时避免一次 Pipeline 塞入过多命令。
func (c *concurrencyCache) readIndexLoads(ctx context.Context, spec slotIndexSpec, members []string, now int64) ([]activeIndexLoad, []string, error) {
	loads := make([]activeIndexLoad, 0, len(members))
	staleMembers := make([]string, 0)
	candidates := make([]activeIndexLoad, 0, len(members))
	for _, member := range members {
		id, err := strconv.ParseInt(member, 10, 64)
		if err != nil || id <= 0 {
			staleMembers = append(staleMembers, member)
			continue
		}
		candidates = append(candidates, activeIndexLoad{id: id, member: member})
	}

	cutoffTime := now - int64(c.slotTTLSeconds)
	for start := 0; start < len(candidates); start += activeIndexPipelineChunkSize {
		end := start + activeIndexPipelineChunkSize
		if end > len(candidates) {
			end = len(candidates)
		}
		chunk := candidates[start:end]

		pipe := c.rdb.Pipeline()
		type loadCmd struct {
			activeIndexLoad
			zcardCmd *redis.IntCmd
			getCmd   *redis.StringCmd
		}
		cmds := make([]loadCmd, 0, len(chunk))
		for _, candidate := range chunk {
			slotKey := spec.slotKey(candidate.id)
			waitKey := spec.waitKey(candidate.id)
			pipe.ZRemRangeByScore(ctx, slotKey, "-inf", strconv.FormatInt(cutoffTime, 10))
			cmds = append(cmds, loadCmd{
				activeIndexLoad: candidate,
				zcardCmd:        pipe.ZCard(ctx, slotKey),
				getCmd:          pipe.Get(ctx, waitKey),
			})
		}
		if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
			return nil, nil, fmt.Errorf("pipeline exec: %w", err)
		}
		for _, cmd := range cmds {
			waitCount := 0
			if v, err := cmd.getCmd.Int(); err == nil && v > 0 {
				waitCount = v
			}
			loads = append(loads, activeIndexLoad{
				id:        cmd.id,
				member:    cmd.member,
				slotCount: int(cmd.zcardCmd.Val()),
				waitCount: waitCount,
			})
		}
	}

	return loads, staleMembers, nil
}

// removeActiveIndexMembers 清理无效 member；这是辅助索引的维护动作，调用方无需因为失败中断主流程。
func (c *concurrencyCache) removeActiveIndexMembers(ctx context.Context, indexKey string, members []string) {
	if len(members) == 0 {
		return
	}
	args := make([]any, 0, len(members))
	for _, member := range members {
		args = append(args, member)
	}
	if err := c.rdb.ZRem(ctx, indexKey, args...).Err(); err != nil {
		logger.LegacyPrintf("repository.concurrency", "Warning: remove %d active index members from %s failed: %v", len(members), indexKey, err)
	}
}

// runScriptInt64Pair 执行返回两元素整数数组的 Lua 脚本并解析（如 {result, now}）。
func runScriptInt64Pair(ctx context.Context, rdb *redis.Client, script *redis.Script, keys []string, args ...any) (int64, int64, error) {
	raw, err := script.Run(ctx, rdb, keys, args...).Result()
	if err != nil {
		return 0, 0, err
	}
	first, err := redisScriptInt64At(raw, 0)
	if err != nil {
		return 0, 0, fmt.Errorf("parse script value 0: %w", err)
	}
	second, err := redisScriptInt64At(raw, 1)
	if err != nil {
		return 0, 0, fmt.Errorf("parse script value 1: %w", err)
	}
	return first, second, nil
}

// Account slot operations

func (c *concurrencyCache) AcquireAccountSlot(ctx context.Context, accountID int64, maxConcurrency int, requestID string) (bool, error) {
	key := accountSlotKey(accountID)
	// 时间戳在 Lua 脚本内使用 Redis TIME 命令获取，确保多实例时钟一致
	result, now, err := runScriptInt64Pair(ctx, c.rdb, acquireScript, []string{key, liveAccountSlotKey(accountID)}, maxConcurrency, c.slotTTLSeconds, requestID)
	if err != nil {
		return false, err
	}
	if result == 1 {
		// 成功占槽后标记活跃账号，后台清理即可从索引定位候选账号。
		c.touchActiveIndexAt(ctx, accountActiveIndexKey, accountID, now+int64(c.slotTTLSeconds))
	}
	return result == 1, nil
}

func (c *concurrencyCache) ReleaseAccountSlot(ctx context.Context, accountID int64, requestID string) error {
	key := accountSlotKey(accountID)
	if err := c.rdb.ZRem(ctx, key, requestID).Err(); err != nil {
		return err
	}
	// 释放后用真实负载刷新索引；若没有槽位和等待计数，会移除索引 member。
	c.refreshAccountActiveIndex(ctx, accountID)
	return nil
}

func (c *concurrencyCache) GetAccountConcurrency(ctx context.Context, accountID int64) (int, error) {
	key := accountSlotKey(accountID)
	// 时间戳在 Lua 脚本内使用 Redis TIME 命令获取
	result, err := getCountScript.Run(ctx, c.rdb, []string{key, liveAccountSlotKey(accountID)}, c.slotTTLSeconds).Int()
	if err != nil {
		return 0, err
	}
	return result, nil
}

func (c *concurrencyCache) GetAccountConcurrencyBatch(ctx context.Context, accountIDs []int64) (map[int64]int, error) {
	if len(accountIDs) == 0 {
		return map[int64]int{}, nil
	}

	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}
	cutoffTime := now.Unix() - int64(c.slotTTLSeconds)

	pipe := c.rdb.Pipeline()
	type accountCmd struct {
		accountID int64
		zcardCmd  *redis.IntCmd
		liveCmd   *redis.IntCmd
	}
	cmds := make([]accountCmd, 0, len(accountIDs))
	for _, accountID := range accountIDs {
		slotKey := accountSlotKeyPrefix + strconv.FormatInt(accountID, 10)
		liveKey := liveAccountSlotKeyPrefix + strconv.FormatInt(accountID, 10)
		pipe.ZRemRangeByScore(ctx, slotKey, "-inf", strconv.FormatInt(cutoffTime, 10))
		pipe.ZRemRangeByScore(ctx, liveKey, "-inf", strconv.FormatInt(now.Unix()-liveLeaseTTLSeconds, 10))
		cmds = append(cmds, accountCmd{
			accountID: accountID,
			zcardCmd:  pipe.ZCard(ctx, slotKey),
			liveCmd:   pipe.ZCard(ctx, liveKey),
		})
	}

	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}

	result := make(map[int64]int, len(accountIDs))
	for _, cmd := range cmds {
		result[cmd.accountID] = int(cmd.zcardCmd.Val() + cmd.liveCmd.Val())
	}
	return result, nil
}

func (c *concurrencyCache) AcquireAccountProxySlot(ctx context.Context, accountID int64, slots []service.AccountProxySlotSpec, requestID string) (int64, bool, error) {
	if accountID <= 0 || len(slots) == 0 || requestID == "" {
		return 0, false, nil
	}
	keys := make([]string, 0, len(slots)+1)
	args := make([]any, 0, len(slots)*3+2)
	args = append(args, c.slotTTLSeconds, requestID)
	for _, slot := range slots {
		if slot.ProxyID <= 0 || slot.MaxConcurrency <= 0 {
			return 0, false, fmt.Errorf("invalid account proxy slot: proxy=%d max=%d", slot.ProxyID, slot.MaxConcurrency)
		}
		keys = append(keys, accountProxySlotKey(accountID, slot.ProxyID))
		args = append(args, slot.MaxConcurrency, slot.RoutePriority, slot.ProxyID)
	}
	keys = append(keys, accountProxyCursorKey(accountID))
	proxyID, _, err := runScriptInt64Pair(ctx, c.rdb, acquireAccountProxyScript, keys, args...)
	if err != nil {
		return 0, false, err
	}
	return proxyID, proxyID > 0, nil
}

func (c *concurrencyCache) ReleaseAccountProxySlot(ctx context.Context, accountID, proxyID int64, requestID string) error {
	if accountID <= 0 || proxyID <= 0 || requestID == "" {
		return nil
	}
	return c.rdb.ZRem(ctx, accountProxySlotKey(accountID, proxyID), requestID).Err()
}

func (c *concurrencyCache) GetAccountProxyAdaptiveRouteStats(ctx context.Context, routes []service.AccountProxyAdaptiveRouteKey) (map[string]service.AccountProxyAdaptiveRouteStats, error) {
	result := make(map[string]service.AccountProxyAdaptiveRouteStats, len(routes))
	if len(routes) == 0 {
		return result, nil
	}
	pipe := c.rdb.Pipeline()
	commands := make([]*redis.MapStringStringCmd, len(routes))
	for i, route := range routes {
		commands[i] = pipe.HGetAll(ctx, accountProxyAdaptiveRouteKey(route))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	for i, command := range commands {
		values := command.Val()
		if len(values) == 0 {
			continue
		}
		stats := service.AccountProxyAdaptiveRouteStats{
			Successes:        parseAdaptiveInt64(values["successes"]),
			TransientErrors:  parseAdaptiveInt64(values["transient_errors"]),
			ExactModels:      parseAdaptiveInt64(values["exact_models"]),
			MismatchedModels: parseAdaptiveInt64(values["mismatched_models"]),
			RecentErrorRate:  parseAdaptiveFloat64(values["recent_error_rate"]),
			RecentModelScore: parseAdaptiveFloat64(values["recent_model_score"]),
			LastModelKnown:   values["last_model_known"] == "1",
			EWMATTFTMs:       parseAdaptiveFloat64(values["ewma_ttft_ms"]),
			EWMATTFTVariance: parseAdaptiveFloat64(values["ewma_ttft_variance"]),
		}
		if observed := parseAdaptiveInt64(values["last_observed_at"]); observed > 0 {
			stats.LastObservedAt = time.Unix(observed, 0)
		}
		result[routes[i].CacheID()] = stats
	}
	return result, nil
}

func (c *concurrencyCache) RecordAccountProxyAdaptiveRouteOutcome(ctx context.Context, outcome service.AccountProxyAdaptiveRouteOutcome) error {
	ttl := outcome.TTL
	if ttl <= 0 || ttl > 30*time.Minute {
		ttl = 30 * time.Minute
	}
	ttft := -1
	if outcome.FirstTokenMs != nil && *outcome.FirstTokenMs >= 0 {
		ttft = *outcome.FirstTokenMs
	}
	_, err := recordAccountProxyAdaptiveOutcomeScript.Run(ctx, c.rdb, []string{accountProxyAdaptiveRouteKey(outcome.Route)},
		boolInt(outcome.Success), boolInt(outcome.TransientFailure), boolInt(outcome.ModelKnown), boolInt(outcome.ModelExact), ttft, int(ttl.Seconds())).Result()
	return err
}

func (c *concurrencyCache) ClaimAccountProxyAdaptiveRouteProbe(ctx context.Context, route service.AccountProxyAdaptiveRouteKey, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	return c.rdb.SetNX(ctx, accountProxyAdaptiveProbeKey(route), route.ProxyHash, ttl).Result()
}

func accountProxyAdaptiveRouteKey(route service.AccountProxyAdaptiveRouteKey) string {
	return accountProxyAdaptiveKeyPrefix + strconv.FormatInt(route.AccountID, 10) + ":" + route.ModelHash + ":" + route.ProxyHash
}

func accountProxyAdaptiveProbeKey(route service.AccountProxyAdaptiveRouteKey) string {
	return accountProxyAdaptiveKeyPrefix + strconv.FormatInt(route.AccountID, 10) + ":" + route.ModelHash + ":probe"
}

func parseAdaptiveInt64(value string) int64 {
	parsed, _ := strconv.ParseInt(value, 10, 64)
	return parsed
}

func parseAdaptiveFloat64(value string) float64 {
	parsed, _ := strconv.ParseFloat(value, 64)
	return parsed
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (c *concurrencyCache) GetAccountProxyConcurrency(ctx context.Context, accountID int64, proxyIDs []int64) (map[int64]int, error) {
	all, err := c.GetAccountsProxyConcurrency(ctx, map[int64][]int64{accountID: proxyIDs})
	if err != nil {
		return nil, err
	}
	if counts := all[accountID]; counts != nil {
		return counts, nil
	}
	return map[int64]int{}, nil
}

func (c *concurrencyCache) GetAccountsProxyConcurrency(ctx context.Context, accounts map[int64][]int64) (map[int64]map[int64]int, error) {
	result := make(map[int64]map[int64]int, len(accounts))
	if len(accounts) == 0 {
		return result, nil
	}
	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}
	cutoff := strconv.FormatInt(now.Unix()-int64(c.slotTTLSeconds), 10)
	pipe := c.rdb.Pipeline()
	type proxyCmd struct {
		accountID int64
		proxyID   int64
		count     *redis.IntCmd
	}
	cmds := make([]proxyCmd, 0)
	for accountID, proxyIDs := range accounts {
		if accountID <= 0 {
			continue
		}
		seen := make(map[int64]struct{}, len(proxyIDs))
		for _, proxyID := range proxyIDs {
			if proxyID <= 0 {
				continue
			}
			if _, exists := seen[proxyID]; exists {
				continue
			}
			seen[proxyID] = struct{}{}
			key := accountProxySlotKey(accountID, proxyID)
			pipe.ZRemRangeByScore(ctx, key, "-inf", cutoff)
			cmds = append(cmds, proxyCmd{accountID: accountID, proxyID: proxyID, count: pipe.ZCard(ctx, key)})
		}
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	for _, cmd := range cmds {
		if result[cmd.accountID] == nil {
			result[cmd.accountID] = make(map[int64]int)
		}
		result[cmd.accountID][cmd.proxyID] = int(cmd.count.Val())
	}
	return result, nil
}

// User slot operations

func (c *concurrencyCache) AcquireUserSlot(ctx context.Context, userID int64, maxConcurrency int, requestID string) (bool, error) {
	key := userSlotKey(userID)
	// 时间戳在 Lua 脚本内使用 Redis TIME 命令获取，确保多实例时钟一致
	result, now, err := runScriptInt64Pair(ctx, c.rdb, acquireScript, []string{key, liveUserSlotKey(userID)}, maxConcurrency, c.slotTTLSeconds, requestID)
	if err != nil {
		return false, err
	}
	if result == 1 {
		// 成功占槽后标记活跃用户，避免启动清理依赖全量 SCAN。
		c.touchActiveIndexAt(ctx, userActiveIndexKey, userID, now+int64(c.slotTTLSeconds))
	}
	return result == 1, nil
}

func (c *concurrencyCache) ReleaseUserSlot(ctx context.Context, userID int64, requestID string) error {
	key := userSlotKey(userID)
	if err := c.rdb.ZRem(ctx, key, requestID).Err(); err != nil {
		return err
	}
	// 释放后按 Redis 中剩余负载修正索引状态。
	c.refreshUserActiveIndex(ctx, userID)
	return nil
}

func (c *concurrencyCache) GetUserConcurrency(ctx context.Context, userID int64) (int, error) {
	key := userSlotKey(userID)
	// 时间戳在 Lua 脚本内使用 Redis TIME 命令获取
	result, err := getCountScript.Run(ctx, c.rdb, []string{key, liveUserSlotKey(userID)}, c.slotTTLSeconds).Int()
	if err != nil {
		return 0, err
	}
	return result, nil
}

func (c *concurrencyCache) TrackAPIKeySlot(ctx context.Context, apiKeyID int64, requestID string) error {
	key := apiKeySlotKey(apiKeyID)
	_, err := trackSlotScript.Run(ctx, c.rdb, []string{key}, c.slotTTLSeconds, requestID).Result()
	return err
}

func (c *concurrencyCache) ReleaseAPIKeySlot(ctx context.Context, apiKeyID int64, requestID string) error {
	key := apiKeySlotKey(apiKeyID)
	return c.rdb.ZRem(ctx, key, requestID).Err()
}

func (c *concurrencyCache) TrackGroupRequestSlot(ctx context.Context, groupID, userID int64, requestID string) error {
	if c == nil || c.rdb == nil || groupID <= 0 || userID <= 0 || requestID == "" {
		return nil
	}
	_, err := trackSlotScript.Run(
		ctx,
		c.rdb,
		[]string{groupRequestSlotKey(groupID)},
		c.slotTTLSeconds,
		groupRequestSlotMember(userID, requestID),
	).Result()
	return err
}

func (c *concurrencyCache) ReleaseGroupRequestSlot(ctx context.Context, groupID, userID int64, requestID string) error {
	if c == nil || c.rdb == nil || groupID <= 0 || userID <= 0 || requestID == "" {
		return nil
	}
	return c.rdb.ZRem(ctx, groupRequestSlotKey(groupID), groupRequestSlotMember(userID, requestID)).Err()
}

func (c *concurrencyCache) GetGroupRequestConcurrencyBatch(ctx context.Context, groupIDs []int64) (map[int64]int, error) {
	result := make(map[int64]int, len(groupIDs))
	if len(groupIDs) == 0 {
		return result, nil
	}
	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}
	cutoffTime := now.Unix() - int64(c.slotTTLSeconds)

	pipe := c.rdb.Pipeline()
	type groupCmd struct {
		groupID int64
		zcard   *redis.IntCmd
	}
	cmds := make([]groupCmd, 0, len(groupIDs))
	for _, groupID := range groupIDs {
		key := groupRequestSlotKey(groupID)
		pipe.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(cutoffTime, 10))
		cmds = append(cmds, groupCmd{groupID: groupID, zcard: pipe.ZCard(ctx, key)})
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}
	for _, cmd := range cmds {
		result[cmd.groupID] = int(cmd.zcard.Val())
	}
	return result, nil
}

func (c *concurrencyCache) GetGroupUserRequestConcurrency(ctx context.Context, groupID int64) (map[int64]int, time.Time, error) {
	if c == nil || c.rdb == nil || groupID <= 0 {
		return nil, time.Time{}, errors.New("group request concurrency cache unavailable")
	}
	values, err := groupAccountSnapshotScript.Run(
		ctx,
		c.rdb,
		[]string{groupRequestSlotKey(groupID)},
		c.slotTTLSeconds,
	).StringSlice()
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("read group user request concurrency: %w", err)
	}
	if len(values) == 0 {
		return nil, time.Time{}, errors.New("group request concurrency snapshot missing timestamp")
	}
	snapshotUnix, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("parse group request concurrency snapshot timestamp: %w", err)
	}

	counts := make(map[int64]int)
	for _, member := range values[1:] {
		userID, ok := parseGroupRequestSlotMember(member)
		if !ok {
			continue
		}
		counts[userID]++
	}
	return counts, time.Unix(snapshotUnix, 0).UTC(), nil
}

func (c *concurrencyCache) TrackGroupSlot(ctx context.Context, groupID, accountID int64, requestID string) error {
	if c == nil || c.rdb == nil || groupID <= 0 || accountID <= 0 || requestID == "" {
		return nil
	}
	_, err := trackSlotScript.Run(ctx, c.rdb, []string{groupSlotKey(groupID)}, groupSlotTTLSeconds, groupSlotMember(accountID, requestID)).Result()
	return err
}

func (c *concurrencyCache) ReleaseGroupSlot(ctx context.Context, groupID, accountID int64, requestID string) error {
	if c == nil || c.rdb == nil || groupID <= 0 || accountID <= 0 || requestID == "" {
		return nil
	}
	return c.rdb.ZRem(ctx, groupSlotKey(groupID), groupSlotMember(accountID, requestID)).Err()
}

func (c *concurrencyCache) TrackUserGroupAccountSlot(ctx context.Context, userID, groupID, accountID int64, requestID string) error {
	if c == nil || c.rdb == nil || userID <= 0 || groupID <= 0 || accountID <= 0 || requestID == "" {
		return nil
	}
	if _, err := trackSlotScript.Run(
		ctx,
		c.rdb,
		[]string{userGroupAccountSlotKey(userID, groupID)},
		groupSlotTTLSeconds,
		groupSlotMember(accountID, requestID),
	).Result(); err != nil {
		return err
	}

	// The index is display-only. Keep the lease itself authoritative even if an
	// index refresh has a transient failure; the next request refreshes it.
	indexKey := userGroupAccountActiveUsersKey(groupID)
	expiresAt := time.Now().Add(time.Duration(groupSlotTTLSeconds) * time.Second).Unix()
	if err := c.rdb.ZAdd(ctx, indexKey, redis.Z{Score: float64(expiresAt), Member: strconv.FormatInt(userID, 10)}).Err(); err != nil {
		logger.LegacyPrintf("repository.concurrency", "Warning: failed to index user group account slot for user=%d group=%d: %v", userID, groupID, err)
		return nil
	}
	if err := c.rdb.Expire(ctx, indexKey, time.Duration(groupSlotTTLSeconds)*time.Second).Err(); err != nil {
		logger.LegacyPrintf("repository.concurrency", "Warning: failed to expire user group account index for group=%d: %v", groupID, err)
	}
	return nil
}

func (c *concurrencyCache) ReleaseUserGroupAccountSlot(ctx context.Context, userID, groupID, accountID int64, requestID string) error {
	if c == nil || c.rdb == nil || userID <= 0 || groupID <= 0 || accountID <= 0 || requestID == "" {
		return nil
	}
	return c.rdb.ZRem(ctx, userGroupAccountSlotKey(userID, groupID), groupSlotMember(accountID, requestID)).Err()
}

func (c *concurrencyCache) GetGroupConcurrencyBatch(ctx context.Context, groupIDs []int64) (map[int64]int, error) {
	result := make(map[int64]int, len(groupIDs))
	if len(groupIDs) == 0 {
		return result, nil
	}
	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}
	cutoffTime := now.Unix() - groupSlotTTLSeconds

	pipe := c.rdb.Pipeline()
	type groupCmd struct {
		groupID int64
		zcard   *redis.IntCmd
	}
	cmds := make([]groupCmd, 0, len(groupIDs))
	for _, groupID := range groupIDs {
		key := groupSlotKey(groupID)
		pipe.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(cutoffTime, 10))
		cmds = append(cmds, groupCmd{groupID: groupID, zcard: pipe.ZCard(ctx, key)})
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}
	for _, cmd := range cmds {
		result[cmd.groupID] = int(cmd.zcard.Val())
	}
	return result, nil
}

func (c *concurrencyCache) GetGroupAccountConcurrency(ctx context.Context, groupID int64) (map[int64]int, bool, time.Time, error) {
	if c == nil || c.rdb == nil || groupID <= 0 {
		return nil, false, time.Time{}, errors.New("group concurrency cache unavailable")
	}
	values, err := groupAccountSnapshotScript.Run(
		ctx,
		c.rdb,
		[]string{groupSlotKey(groupID)},
		groupSlotTTLSeconds,
	).StringSlice()
	if err != nil {
		return nil, false, time.Time{}, fmt.Errorf("read group account concurrency: %w", err)
	}
	if len(values) == 0 {
		return nil, false, time.Time{}, errors.New("group concurrency snapshot missing timestamp")
	}
	snapshotUnix, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil {
		return nil, false, time.Time{}, fmt.Errorf("parse group concurrency snapshot timestamp: %w", err)
	}

	counts := make(map[int64]int)
	complete := true
	for _, member := range values[1:] {
		accountID, ok := parseGroupSlotMember(member)
		if !ok {
			complete = false
			continue
		}
		counts[accountID]++
	}
	return counts, complete, time.Unix(snapshotUnix, 0).UTC(), nil
}

// GetPoolViewerConcurrency reads only this viewer's active account leases. A
// shared group is queried once even when it has many accounts in the pool.
func (c *concurrencyCache) GetPoolViewerConcurrency(ctx context.Context, userID int64, groupIDs []int64) (map[int64]int, error) {
	if c == nil || c.rdb == nil || userID <= 0 {
		return nil, service.ErrUserGroupAccountConcurrencySnapshotUnavailable
	}
	counts := make(map[int64]int)
	groups := uniquePositiveInt64s(groupIDs)
	if len(groups) == 0 {
		return counts, nil
	}
	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}
	active := &redis.ZRangeBy{Min: "(" + strconv.FormatInt(now.Unix()-groupSlotTTLSeconds, 10), Max: "+inf"}
	pipe := c.rdb.Pipeline()
	commands := make([]*redis.StringSliceCmd, 0, len(groups))
	for _, groupID := range groups {
		commands = append(commands, pipe.ZRangeByScore(ctx, userGroupAccountSlotKey(userID, groupID), active))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("read pool viewer account slots: %w", err)
	}
	for _, command := range commands {
		for _, member := range command.Val() {
			accountID, ok := parseGroupSlotMember(member)
			if !ok {
				return nil, service.ErrUserGroupAccountConcurrencySnapshotIncomplete
			}
			counts[accountID]++
		}
	}
	return counts, nil
}

func (c *concurrencyCache) GetUserGroupAccountConcurrency(ctx context.Context, groupID int64) (map[int64]map[int64]int, bool, time.Time, error) {
	if c == nil || c.rdb == nil || groupID <= 0 {
		return nil, false, time.Time{}, errors.New("user group account concurrency cache unavailable")
	}
	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, false, time.Time{}, fmt.Errorf("redis TIME: %w", err)
	}
	nowUnix := now.Unix()
	indexKey := userGroupAccountActiveUsersKey(groupID)
	if err := c.rdb.ZRemRangeByScore(ctx, indexKey, "-inf", strconv.FormatInt(nowUnix, 10)).Err(); err != nil {
		return nil, false, time.Time{}, fmt.Errorf("prune user group account index: %w", err)
	}
	userMembers, err := c.rdb.ZRange(ctx, indexKey, 0, -1).Result()
	if err != nil {
		return nil, false, time.Time{}, fmt.Errorf("list active user group account users: %w", err)
	}

	counts := make(map[int64]map[int64]int)
	complete := true
	cutoffTime := nowUnix - groupSlotTTLSeconds
	type userSlotCommands struct {
		userID  int64
		members *redis.StringSliceCmd
	}
	commands := make([]userSlotCommands, 0, len(userMembers))
	pipe := c.rdb.Pipeline()
	for _, userMember := range userMembers {
		userID, parseErr := strconv.ParseInt(userMember, 10, 64)
		if parseErr != nil || userID <= 0 {
			complete = false
			continue
		}
		key := userGroupAccountSlotKey(userID, groupID)
		pipe.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(cutoffTime, 10))
		commands = append(commands, userSlotCommands{userID: userID, members: pipe.ZRange(ctx, key, 0, -1)})
	}
	if len(commands) > 0 {
		if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
			return nil, false, time.Time{}, fmt.Errorf("read user group account slots: %w", err)
		}
	}
	for _, command := range commands {
		accountCounts := make(map[int64]int)
		for _, member := range command.members.Val() {
			accountID, ok := parseGroupSlotMember(member)
			if !ok {
				complete = false
				continue
			}
			accountCounts[accountID]++
		}
		if len(accountCounts) > 0 {
			counts[command.userID] = accountCounts
		}
	}
	return counts, complete, now.UTC(), nil
}

func (c *concurrencyCache) AcquireOpenAIWSIngressLease(ctx context.Context, apiKeyID int64, maxConnections int, leaseID string) (bool, error) {
	if c == nil || c.rdb == nil || apiKeyID <= 0 || maxConnections <= 0 || leaseID == "" {
		return false, nil
	}
	result, err := acquireOpenAIWSIngressLeaseScript.Run(
		ctx,
		c.rdb,
		[]string{openAIWSIngressLeaseKey(apiKeyID)},
		maxConnections,
		openAIWSIngressLeaseTTLSeconds,
		leaseID,
	).Int()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

func (c *concurrencyCache) RefreshOpenAIWSIngressLease(ctx context.Context, apiKeyID int64, leaseID string) (bool, error) {
	if c == nil || c.rdb == nil || apiKeyID <= 0 || leaseID == "" {
		return false, nil
	}
	result, err := refreshOpenAIWSIngressLeaseScript.Run(
		ctx,
		c.rdb,
		[]string{openAIWSIngressLeaseKey(apiKeyID)},
		openAIWSIngressLeaseTTLSeconds,
		leaseID,
	).Int()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

func (c *concurrencyCache) ReleaseOpenAIWSIngressLease(ctx context.Context, apiKeyID int64, leaseID string) error {
	if c == nil || c.rdb == nil || apiKeyID <= 0 || leaseID == "" {
		return nil
	}
	return c.rdb.ZRem(ctx, openAIWSIngressLeaseKey(apiKeyID), leaseID).Err()
}

func (c *concurrencyCache) AcquireLiveLease(
	ctx context.Context,
	accountID int64,
	accountMax int,
	userID int64,
	userMax int,
	apiKeyID int64,
	leaseID string,
	replacingRegularSlots bool,
) (bool, error) {
	if c == nil || c.rdb == nil || accountID <= 0 || userID <= 0 || apiKeyID <= 0 || leaseID == "" {
		return false, nil
	}
	replacing := 0
	if replacingRegularSlots {
		replacing = 1
	}
	result, err := acquireLiveLeaseScript.Run(ctx, c.rdb, []string{
		accountSlotKey(accountID),
		liveAccountSlotKey(accountID),
		userSlotKey(userID),
		liveUserSlotKey(userID),
		liveAPIKeySlotKey(apiKeyID),
	}, accountMax, userMax, liveLeaseTTLSeconds, leaseID, replacing).Int()
	return result == 1, err
}

func (c *concurrencyCache) RefreshLiveLease(ctx context.Context, accountID, userID, apiKeyID int64, leaseID string) (bool, error) {
	if c == nil || c.rdb == nil || leaseID == "" {
		return false, nil
	}
	result, err := refreshLiveLeaseScript.Run(ctx, c.rdb, []string{
		liveAccountSlotKey(accountID),
		liveUserSlotKey(userID),
		liveAPIKeySlotKey(apiKeyID),
	}, liveLeaseTTLSeconds, leaseID).Int()
	return result == 1, err
}

func (c *concurrencyCache) ReleaseLiveLease(ctx context.Context, accountID, userID, apiKeyID int64, leaseID string) error {
	if c == nil || c.rdb == nil || leaseID == "" {
		return nil
	}
	pipe := c.rdb.TxPipeline()
	pipe.ZRem(ctx, liveAccountSlotKey(accountID), leaseID)
	pipe.ZRem(ctx, liveUserSlotKey(userID), leaseID)
	pipe.ZRem(ctx, liveAPIKeySlotKey(apiKeyID), leaseID)
	_, err := pipe.Exec(ctx)
	return err
}

func (c *concurrencyCache) GetAPIKeyConcurrencyBatch(ctx context.Context, apiKeyIDs []int64) (map[int64]int, error) {
	if len(apiKeyIDs) == 0 {
		return map[int64]int{}, nil
	}

	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}
	cutoffTime := now.Unix() - int64(c.slotTTLSeconds)

	pipe := c.rdb.Pipeline()
	type apiKeyCmd struct {
		apiKeyID int64
		zcardCmd *redis.IntCmd
		liveCmd  *redis.IntCmd
	}
	cmds := make([]apiKeyCmd, 0, len(apiKeyIDs))
	for _, apiKeyID := range apiKeyIDs {
		slotKey := apiKeySlotKeyPrefix + strconv.FormatInt(apiKeyID, 10)
		liveKey := liveAPIKeySlotKeyPrefix + strconv.FormatInt(apiKeyID, 10)
		pipe.ZRemRangeByScore(ctx, slotKey, "-inf", strconv.FormatInt(cutoffTime, 10))
		pipe.ZRemRangeByScore(ctx, liveKey, "-inf", strconv.FormatInt(now.Unix()-liveLeaseTTLSeconds, 10))
		cmds = append(cmds, apiKeyCmd{
			apiKeyID: apiKeyID,
			zcardCmd: pipe.ZCard(ctx, slotKey),
			liveCmd:  pipe.ZCard(ctx, liveKey),
		})
	}

	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}

	result := make(map[int64]int, len(apiKeyIDs))
	for _, cmd := range cmds {
		result[cmd.apiKeyID] = int(cmd.zcardCmd.Val() + cmd.liveCmd.Val())
	}
	return result, nil
}

// Wait queue operations

func (c *concurrencyCache) IncrementWaitCount(ctx context.Context, userID int64, maxWait int) (bool, error) {
	key := waitQueueKey(userID)
	result, now, err := runScriptInt64Pair(ctx, c.rdb, incrementWaitScript, []string{key}, maxWait, c.waitQueueTTLSeconds)
	if err != nil {
		return false, err
	}
	if result == 1 {
		// 等待队列也会让用户保持“活跃”，否则槽位为 0 时后台任务可能漏看等待计数。
		c.touchActiveIndexAt(ctx, userActiveIndexKey, userID, now+int64(c.waitQueueTTLSeconds))
	}
	return result == 1, nil
}

func (c *concurrencyCache) DecrementWaitCount(ctx context.Context, userID int64) error {
	key := waitQueueKey(userID)
	_, err := decrementWaitScript.Run(ctx, c.rdb, []string{key}).Result()
	if err == nil {
		// 等待数减少后重新判断是否还需要保留索引。
		c.refreshUserActiveIndex(ctx, userID)
	}
	return err
}

// Account wait queue operations

func (c *concurrencyCache) IncrementAccountWaitCount(ctx context.Context, accountID int64, maxWait int) (bool, error) {
	key := accountWaitKey(accountID)
	result, now, err := runScriptInt64Pair(ctx, c.rdb, incrementAccountWaitScript, []string{key}, maxWait, c.waitQueueTTLSeconds)
	if err != nil {
		return false, err
	}
	if result == 1 {
		// 账号级等待队列同样写入账号活跃索引，供负载查询和清理任务使用。
		c.touchActiveIndexAt(ctx, accountActiveIndexKey, accountID, now+int64(c.waitQueueTTLSeconds))
	}
	return result == 1, nil
}

func (c *concurrencyCache) DecrementAccountWaitCount(ctx context.Context, accountID int64) error {
	key := accountWaitKey(accountID)
	_, err := decrementWaitScript.Run(ctx, c.rdb, []string{key}).Result()
	if err == nil {
		// 等待计数归零后索引需要同步删除，避免后台任务反复处理空账号。
		c.refreshAccountActiveIndex(ctx, accountID)
	}
	return err
}

func (c *concurrencyCache) GetAccountWaitingCount(ctx context.Context, accountID int64) (int, error) {
	key := accountWaitKey(accountID)
	val, err := c.rdb.Get(ctx, key).Int()
	if err != nil && !errors.Is(err, redis.Nil) {
		return 0, err
	}
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return val, nil
}

func (c *concurrencyCache) GetAccountsLoadBatch(ctx context.Context, accounts []service.AccountWithConcurrency) (map[int64]*service.AccountLoadInfo, error) {
	if len(accounts) == 0 {
		return map[int64]*service.AccountLoadInfo{}, nil
	}

	// 使用 Pipeline 替代 Lua 脚本，兼容 Redis Cluster（Lua 内动态拼 key 会 CROSSSLOT）。
	// 每个账号执行 3 个命令：ZREMRANGEBYSCORE（清理过期）、ZCARD（并发数）、GET（等待数）。
	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}
	cutoffTime := now.Unix() - int64(c.slotTTLSeconds)

	pipe := c.rdb.Pipeline()

	type accountCmds struct {
		id             int64
		maxConcurrency int
		zcardCmd       *redis.IntCmd
		liveCmd        *redis.IntCmd
		getCmd         *redis.StringCmd
	}
	cmds := make([]accountCmds, 0, len(accounts))
	for _, acc := range accounts {
		slotKey := accountSlotKeyPrefix + strconv.FormatInt(acc.ID, 10)
		liveKey := liveAccountSlotKeyPrefix + strconv.FormatInt(acc.ID, 10)
		waitKey := accountWaitKeyPrefix + strconv.FormatInt(acc.ID, 10)
		pipe.ZRemRangeByScore(ctx, slotKey, "-inf", strconv.FormatInt(cutoffTime, 10))
		pipe.ZRemRangeByScore(ctx, liveKey, "-inf", strconv.FormatInt(now.Unix()-liveLeaseTTLSeconds, 10))
		ac := accountCmds{
			id:             acc.ID,
			maxConcurrency: acc.MaxConcurrency,
			zcardCmd:       pipe.ZCard(ctx, slotKey),
			liveCmd:        pipe.ZCard(ctx, liveKey),
			getCmd:         pipe.Get(ctx, waitKey),
		}
		cmds = append(cmds, ac)
	}

	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}

	loadMap := make(map[int64]*service.AccountLoadInfo, len(accounts))
	for _, ac := range cmds {
		currentConcurrency := int(ac.zcardCmd.Val() + ac.liveCmd.Val())
		waitingCount := 0
		if v, err := ac.getCmd.Int(); err == nil {
			waitingCount = v
		}
		loadRate := 0
		if ac.maxConcurrency > 0 {
			loadRate = (currentConcurrency + waitingCount) * 100 / ac.maxConcurrency
		}
		loadMap[ac.id] = &service.AccountLoadInfo{
			AccountID:          ac.id,
			CurrentConcurrency: currentConcurrency,
			WaitingCount:       waitingCount,
			LoadRate:           loadRate,
		}
	}

	return loadMap, nil
}

func (c *concurrencyCache) GetUsersLoadBatch(ctx context.Context, users []service.UserWithConcurrency) (map[int64]*service.UserLoadInfo, error) {
	if len(users) == 0 {
		return map[int64]*service.UserLoadInfo{}, nil
	}

	// 使用 Pipeline 替代 Lua 脚本，兼容 Redis Cluster。
	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}
	cutoffTime := now.Unix() - int64(c.slotTTLSeconds)

	pipe := c.rdb.Pipeline()

	type userCmds struct {
		id             int64
		maxConcurrency int
		zcardCmd       *redis.IntCmd
		liveCmd        *redis.IntCmd
		getCmd         *redis.StringCmd
	}
	cmds := make([]userCmds, 0, len(users))
	for _, u := range users {
		slotKey := userSlotKeyPrefix + strconv.FormatInt(u.ID, 10)
		liveKey := liveUserSlotKeyPrefix + strconv.FormatInt(u.ID, 10)
		waitKey := waitQueueKeyPrefix + strconv.FormatInt(u.ID, 10)
		pipe.ZRemRangeByScore(ctx, slotKey, "-inf", strconv.FormatInt(cutoffTime, 10))
		pipe.ZRemRangeByScore(ctx, liveKey, "-inf", strconv.FormatInt(now.Unix()-liveLeaseTTLSeconds, 10))
		uc := userCmds{
			id:             u.ID,
			maxConcurrency: u.MaxConcurrency,
			zcardCmd:       pipe.ZCard(ctx, slotKey),
			liveCmd:        pipe.ZCard(ctx, liveKey),
			getCmd:         pipe.Get(ctx, waitKey),
		}
		cmds = append(cmds, uc)
	}

	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}

	loadMap := make(map[int64]*service.UserLoadInfo, len(users))
	for _, uc := range cmds {
		currentConcurrency := int(uc.zcardCmd.Val() + uc.liveCmd.Val())
		waitingCount := 0
		if v, err := uc.getCmd.Int(); err == nil {
			waitingCount = v
		}
		loadRate := 0
		if uc.maxConcurrency > 0 {
			loadRate = (currentConcurrency + waitingCount) * 100 / uc.maxConcurrency
		}
		loadMap[uc.id] = &service.UserLoadInfo{
			UserID:             uc.id,
			CurrentConcurrency: currentConcurrency,
			WaitingCount:       waitingCount,
			LoadRate:           loadRate,
		}
	}

	return loadMap, nil
}

func (c *concurrencyCache) CleanupExpiredAccountSlots(ctx context.Context, accountID int64) error {
	key := accountSlotKey(accountID)
	_, err := cleanupExpiredSlotsScript.Run(ctx, c.rdb, []string{key}, c.slotTTLSeconds).Result()
	if err == nil {
		// 单账号清理后同步索引，保持后台批量清理的候选集准确。
		c.refreshAccountActiveIndex(ctx, accountID)
	}
	return err
}

// CleanupExpiredAccountSlotKeys 处理账号与用户两个活跃索引中已到期的候选。
// （方法名中的 Account 是历史遗留，保留以避免接口变更；实际同时回收两个索引，
// 否则 user 索引的过期成员没有任何清理路径，会无界累积。）
func (c *concurrencyCache) CleanupExpiredAccountSlotKeys(ctx context.Context) error {
	if err := c.reconcileExpiredIndexCandidates(ctx, accountSlotIndex); err != nil {
		return err
	}
	return c.reconcileExpiredIndexCandidates(ctx, userSlotIndex)
}

// reconcileExpiredIndexCandidates 处理单个活跃索引中 score 已到期的候选：
// 无真实负载则移除 member；仍有负载则按真实负载批量刷新 score。
func (c *concurrencyCache) reconcileExpiredIndexCandidates(ctx context.Context, spec slotIndexSpec) error {
	now, err := c.redisUnixSeconds(ctx)
	if err != nil {
		return err
	}
	members, err := c.rdb.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key:     spec.indexKey,
		Start:   "-inf",
		Stop:    strconv.FormatInt(now, 10),
		ByScore: true,
		Count:   activeIndexCleanupBatchSize,
	}).Result()
	if err != nil {
		return fmt.Errorf("read expired index %s: %w", spec.indexKey, err)
	}

	loads, staleMembers, err := c.readIndexLoads(ctx, spec, members, now)
	if err != nil {
		return err
	}
	refreshed := make([]redis.Z, 0, len(loads))
	for _, load := range loads {
		if load.slotCount == 0 && load.waitCount <= 0 {
			// 真实槽位和等待数都为空，说明这个索引 member 已经完成使命。
			staleMembers = append(staleMembers, load.member)
			continue
		}
		refreshed = append(refreshed, redis.Z{
			Score:  float64(now + int64(c.activeIndexTTL(load.slotCount, load.waitCount))),
			Member: load.member,
		})
	}
	if len(refreshed) > 0 {
		if err := c.rdb.ZAdd(ctx, spec.indexKey, refreshed...).Err(); err != nil {
			logger.LegacyPrintf("repository.concurrency", "Warning: refresh %d active index members in %s failed: %v", len(refreshed), spec.indexKey, err)
		}
	}
	c.removeActiveIndexMembers(ctx, spec.indexKey, staleMembers)
	return nil
}

// CleanupStaleProcessSlots only reaps slots whose scores expired against Redis time.
// A different process prefix does not prove its owner is dead in shared Redis.
// Keep the prefix argument and empty-prefix no-op for existing callers. Wait
// counters have no owner identity, so only normal decrements and their TTL retire them.
// Cleanup uses both active indexes, including expired index members, without SCAN.
// API Key 槽位（concurrency:api_key:*）是 stats-only 数据：每次 Track/读取都会按分数
// 裁剪过期成员，key 自带 TTL，可在一个 slot TTL 内自愈，因此不参与启动清理。
func (c *concurrencyCache) CleanupStaleProcessSlots(ctx context.Context, activeRequestPrefix string) error {
	if activeRequestPrefix == "" {
		return nil
	}
	now, err := c.redisUnixSeconds(ctx)
	if err != nil {
		return err
	}

	accountMembers, err := c.allIndexMembers(ctx, accountActiveIndexKey)
	if err != nil {
		return err
	}
	if err := c.cleanupStaleProcessSlotsForIndex(ctx, accountSlotIndex, accountMembers, now); err != nil {
		return err
	}

	userMembers, err := c.allIndexMembers(ctx, userActiveIndexKey)
	if err != nil {
		return err
	}
	return c.cleanupStaleProcessSlotsForIndex(ctx, userSlotIndex, userMembers, now)
}

// allIndexMembers 返回索引中全部 member（含 score 已过期的）。
// 启动清理必须覆盖过期成员：长时间停机后 score 过期的候选恰恰最可能持有死进程残留。
func (c *concurrencyCache) allIndexMembers(ctx context.Context, indexKey string) ([]string, error) {
	members, err := c.rdb.ZRange(ctx, indexKey, 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("read active index %s: %w", indexKey, err)
	}
	return members, nil
}

// cleanupStaleProcessSlotsForIndex reuses the normal score cutoff and preserves
// existing slot/wait key TTLs. Either live slots or waiters keep an index active.
func (c *concurrencyCache) cleanupStaleProcessSlotsForIndex(
	ctx context.Context,
	spec slotIndexSpec,
	members []string,
	now int64,
) error {
	loads, staleMembers, err := c.readIndexLoads(ctx, spec, members, now)
	if err != nil {
		return fmt.Errorf("cleanup expired process slots in %s: %w", spec.indexKey, err)
	}
	refreshed := make([]redis.Z, 0)
	for _, load := range loads {
		if load.slotCount > 0 || load.waitCount > 0 {
			refreshed = append(refreshed, redis.Z{
				Score:  float64(now + int64(c.activeIndexTTL(load.slotCount, load.waitCount))),
				Member: load.member,
			})
		} else {
			staleMembers = append(staleMembers, load.member)
		}
	}
	if len(refreshed) > 0 {
		if err := c.rdb.ZAdd(ctx, spec.indexKey, refreshed...).Err(); err != nil {
			logger.LegacyPrintf("repository.concurrency", "Warning: refresh %d active index members in %s failed: %v", len(refreshed), spec.indexKey, err)
		}
	}
	c.removeActiveIndexMembers(ctx, spec.indexKey, staleMembers)
	return nil
}
