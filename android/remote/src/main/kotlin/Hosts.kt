package ai.bizino.camera.remote

import android.content.Context
import org.json.JSONArray
import org.json.JSONObject
import java.net.URI

typealias Schedule = ai.bizino.camera.common.Schedule

/**
 * [alerts]: người dùng muốn được báo về Host này. [schedule]: giờ báo chuyển động, null là lúc nào cũng báo.
 * [saving]: lúc nào thì chép luôn đoạn hình có chuyển động về máy này.
 */
data class SavedHost(val url: String, val name: String, val alerts: Boolean = false, val schedule: Schedule? = null, val saving: Saving = Saving.OFF)

/** Danh sách Host đã quét, nhớ trong máy. */
class Hosts(context: Context) {
    private companion object {
        const val MARK = "mark "
    }

    private val p = context.getSharedPreferences("hosts", Context.MODE_PRIVATE)

    fun all(): List<SavedHost> {
        val a = JSONArray(p.getString("list", "[]"))
        return List(a.length()) { a.getJSONObject(it).run { SavedHost(getString("url"), getString("name"), optBoolean("alerts"), Schedule.parse(optString("schedule")), Saving.parse(optString("saving"))) } }
    }

    /** Quét lại một Host cũ thì giữ nguyên tên đang có. */
    fun add(url: String): SavedHost {
        val list = all()
        return list.firstOrNull { it.url == url } ?: SavedHost(url, URI(url).host).also { save(list + it) }
    }

    fun rename(url: String, name: String) = save(all().map { if (it.url == url) it.copy(name = name) else it })
    fun name(url: String) = all().firstOrNull { it.url == url }?.name

    fun setSchedule(url: String, schedule: Schedule?) = save(all().map { if (it.url == url) it.copy(schedule = schedule) else it })
    fun schedule(url: String) = all().firstOrNull { it.url == url }?.schedule

    fun setSaving(url: String, saving: Saving) = save(all().map { if (it.url == url) it.copy(saving = saving) else it })

    /** Tắt báo thì cũng thôi lưu, vì app biết có chuyển động là nhờ đường báo. */
    fun saving(url: String) = all().firstOrNull { it.url == url && it.alerts }?.saving ?: Saving.OFF

    /** Bật lại thì bắt đầu từ bây giờ, không dội ra những chuyện xảy ra trong lúc tắt. */
    fun setAlerts(url: String, on: Boolean) {
        p.edit().remove(MARK + url).apply()
        save(all().map { if (it.url == url) it.copy(alerts = on) else it })
    }

    fun remove(url: String) {
        p.edit().remove(MARK + url).apply()
        save(all().filter { it.url != url })
    }

    /** Mốc của tin báo cuối cùng đã hiện, để mất mạng hay khởi động lại máy vẫn nhận đủ phần đã lỡ. */
    fun mark(url: String): String? = p.getString(MARK + url, null)
    fun setMark(url: String, mark: String) {
        if (mark != mark(url)) p.edit().putString(MARK + url, mark).apply()
    }

    private fun save(list: List<SavedHost>) {
        val a = JSONArray()
        list.forEach { a.put(JSONObject().put("url", it.url).put("name", it.name).put("alerts", it.alerts).put("schedule", it.schedule?.save()).put("saving", it.saving.save())) }
        p.edit().putString("list", a.toString()).apply()
    }
}

fun hostAddress(text: String): String? = ai.bizino.camera.common.hostAddress(text)

/** Mã mời nằm sau dấu # của đường dẫn /moi; null nếu đây chỉ là địa chỉ Host. */
fun inviteCode(text: String): String? {
    val u = runCatching { URI(text.trim()) }.getOrNull() ?: return null
    return u.fragment?.takeIf { u.path == "/moi" && it.isNotEmpty() }
}
