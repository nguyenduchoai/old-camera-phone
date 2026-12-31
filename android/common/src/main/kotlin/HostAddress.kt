package ai.bizino.camera.common

import java.net.URI

/**
 * Đọc mã QR hay địa chỉ gõ tay thành địa chỉ Host; null nếu không phải. Chỉ nhận địa chỉ nằm trong
 * Tailscale, để quét nhầm một mã quảng cáo thì app không mở trang lạ trong khung của mình.
 */
fun hostAddress(text: String): String? {
    val t = text.trim()
    val u = runCatching { URI(if ("://" in t) t else "http://$t") }.getOrNull() ?: return null
    val host = u.host?.lowercase()?.trimEnd('.') ?: return null
    if (u.userInfo != null || u.port != -1) return null
    val n = host.split('.').map { it.toIntOrNull() }
    val inTailscale = n.size == 4 && n.all { it != null && it in 0..255 } && n[0] == 100 && n[1]!! in 64..127
    val named = host.endsWith(".ts.net") && host.removeSuffix(".ts.net").isNotEmpty()
    return when {
        u.scheme.equals("http", true) && (inTailscale || named) -> "http://$host"
        u.scheme.equals("https", true) && named -> "https://$host"
        else -> null
    }
}
