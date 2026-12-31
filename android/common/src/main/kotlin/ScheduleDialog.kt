package ai.bizino.camera.common

import ai.bizino.camera.common.databinding.ScheduleBinding
import android.app.AlertDialog
import android.app.TimePickerDialog
import android.content.Context
import android.view.LayoutInflater
import android.widget.Button
import android.widget.ToggleButton
import androidx.core.view.isVisible
import java.time.DayOfWeek
import java.time.LocalTime
import java.time.format.TextStyle
import java.util.Locale

/** Chữ trong hộp chọn giờ. [verb] là việc được hẹn giờ, viết thường: "báo", "chép". [note] nói ngoài giờ thì sao. */
class ScheduleWords(val title: String, val verb: String, val note: String)

/** Hộp chọn giờ. [done] nhận null khi chọn lúc nào cũng làm. */
fun askSchedule(context: Context, words: ScheduleWords, now: Schedule?, done: (Schedule?) -> Unit) {
    val ui = ScheduleBinding.inflate(LayoutInflater.from(context))
    ui.always.text = "Lúc nào cũng ${words.verb}"
    ui.some.text = "Chỉ ${words.verb} trong giờ đã chọn"
    ui.note.text = words.note
    val start = now ?: Schedule(DayOfWeek.entries.toSet(), LocalTime.of(22, 0), LocalTime.of(6, 0))
    var from = start.from
    var to = start.to
    val days = DayOfWeek.entries.associateWith { d ->
        (LayoutInflater.from(context).inflate(R.layout.day, ui.days, false) as ToggleButton).apply {
            text = shortName(d)
            textOn = shortName(d)
            textOff = shortName(d)
            contentDescription = d.getDisplayName(TextStyle.FULL, Locale.forLanguageTag("vi"))
            isChecked = d in start.days
            ui.days.addView(this)
        }
    }

    fun chosen() = Schedule(days.filterValues { it.isChecked }.keys, from, to)
    fun draw() {
        ui.details.isVisible = ui.some.isChecked
        ui.from.text = Schedule.clock(from)
        ui.to.text = Schedule.clock(to)
        val s = chosen()
        ui.line.text = if (s.days.isEmpty()) "Chọn ít nhất một ngày." else "${words.verb.replaceFirstChar(Char::uppercase)} từ ${describe(s)}." + if (s.from < s.to) "" else " Đêm tính theo ngày bắt đầu."
    }

    fun pick(button: Button, get: () -> LocalTime, set: (LocalTime) -> Unit) = button.setOnClickListener {
        TimePickerDialog(context, { _, h, m -> set(LocalTime.of(h, m)); draw() }, get().hour, get().minute, true).show()
    }
    pick(ui.from, { from }) { from = it }
    pick(ui.to, { to }) { to = it }
    days.values.forEach { it.setOnCheckedChangeListener { _, _ -> draw() } }
    ui.choice.check(if (now == null) R.id.always else R.id.some)
    ui.choice.setOnCheckedChangeListener { _, _ -> draw() }
    draw()

    val box = AlertDialog.Builder(context).setTitle(words.title).setView(ui.root).setPositiveButton("Lưu", null).setNegativeButton("Huỷ", null).show()
    // Gắn sau khi hiện để chưa chọn ngày nào thì hộp không tự đóng.
    box.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener {
        if (ui.some.isChecked && chosen().days.isEmpty()) return@setOnClickListener
        done(if (ui.some.isChecked) chosen() else null)
        box.dismiss()
    }
}
