package middleware

import (
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-gonic/gin"
)

const (
	EmailVerificationRateLimitMark       = "EV"
	EmailVerificationMaxRequests         = 2    // 30秒内最多2次/IP
	EmailVerificationDuration            = 30   // 30秒时间窗口
	EmailVerificationPerEmailMaxRequests = 5    // 每小时最多5次/邮箱
	EmailVerificationPerEmailDuration    = 3600 // 1小时时间窗口
)

func redisEmailVerificationRateLimiter(c *gin.Context) {
	allowed, _, ttlSeconds, err := redisFixedWindowTake(
		c.Request.Context(),
		redisIPRateLimitKey(EmailVerificationRateLimitMark, c.ClientIP()),
		EmailVerificationMaxRequests,
		EmailVerificationDuration,
	)
	if err != nil {
		memoryEmailVerificationRateLimiter(c)
		return
	}
	if !allowed {
		waitSeconds := int64(EmailVerificationDuration)
		if ttlSeconds > 0 {
			waitSeconds = ttlSeconds
		}
		common.ApiErrorStatus(c, http.StatusTooManyRequests, common.NewMessage("Please wait {{seconds}} seconds before requesting another verification code.", map[string]any{"seconds": waitSeconds}))
		c.Abort()
		return
	}

	// 邮箱限流:同一邮箱每小时最多发送 EmailVerificationPerEmailMaxRequests 次验证码邮件。
	email := c.Query("email")
	if email != "" {
		emailAllowed, _, emailTTLSeconds, emailErr := redisFixedWindowTake(
			c.Request.Context(),
			fmt.Sprintf("%s:email:%s:%s", redisRateLimitNamespace, EmailVerificationRateLimitMark, email),
			EmailVerificationPerEmailMaxRequests,
			EmailVerificationPerEmailDuration,
		)
		if emailErr != nil {
			memoryEmailVerificationRateLimiter(c)
			return
		}
		if !emailAllowed {
			waitMinutes := int64(EmailVerificationPerEmailDuration / 60)
			if emailTTLSeconds > 0 {
				waitMinutes = emailTTLSeconds / 60
			}
			common.ApiErrorStatus(c, http.StatusTooManyRequests, common.NewMessage("This email address has requested too many verification codes. Please wait {{minutes}} minutes before trying again.", map[string]any{"minutes": waitMinutes}))
			c.Abort()
			return
		}
	}

	c.Next()
}

func memoryEmailVerificationRateLimiter(c *gin.Context) {
	ipKey := EmailVerificationRateLimitMark + ":" + c.ClientIP()
	if !inMemoryRateLimiter.Request(ipKey, EmailVerificationMaxRequests, EmailVerificationDuration) {
		common.ApiErrorStatus(c, http.StatusTooManyRequests, common.NewMessage("Please wait before requesting another verification code."))
		c.Abort()
		return
	}

	email := c.Query("email")
	if email != "" {
		emailKey := EmailVerificationRateLimitMark + ":email:" + email
		if !inMemoryRateLimiter.Request(emailKey, EmailVerificationPerEmailMaxRequests, EmailVerificationPerEmailDuration) {
			common.ApiErrorStatus(c, http.StatusTooManyRequests, common.NewMessage("This email address has requested too many verification codes. Please try again later."))
			c.Abort()
			return
		}
	}

	c.Next()
}

func EmailVerificationRateLimit() gin.HandlerFunc {
	// Keep the fallback ready before requests arrive so a concurrent Redis
	// outage cannot race the in-memory limiter's first initialization.
	inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
	return func(c *gin.Context) {
		if common.RedisEnabled {
			redisEmailVerificationRateLimiter(c)
		} else {
			memoryEmailVerificationRateLimiter(c)
		}
	}
}