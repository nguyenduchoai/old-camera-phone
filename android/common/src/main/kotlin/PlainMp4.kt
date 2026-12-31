package ai.bizino.camera.common

import android.annotation.SuppressLint
import android.media.MediaCodec
import android.media.MediaExtractor
import android.media.MediaFormat
import android.media.MediaMuxer
import androidx.annotation.RequiresApi
import java.io.File
import java.io.IOException
import java.io.RandomAccessFile
import java.nio.ByteBuffer

/**
 * Trạm cắt ra MP4 phân mảnh để đứt giữa chừng vẫn phát được, nhưng thư viện ảnh ghi loại tệp đó dài 0 giây và không có giờ quay.
 * Hàm này chép [length] byte đầu của [from] sang một tệp MP4 thường, không nén lại hình. [at] là giờ quay.
 */
@RequiresApi(28)
@SuppressLint("WrongConstant") // cờ khung đầy đủ của hai bên cùng giá trị
internal fun plainMp4(from: File, length: Long, to: File, at: Long) {
    val source = MediaExtractor()
    try {
        from.inputStream().use { source.setDataSource(it.fd, 0, length) }
        val track = (0 until source.trackCount).firstOrNull { source.getTrackFormat(it).getString(MediaFormat.KEY_MIME)?.startsWith("video/") == true } ?: throw IOException("tệp không có hình")
        val format = source.getTrackFormat(track)
        source.selectTrack(track)
        val muxer = MediaMuxer(to.path, MediaMuxer.OutputFormat.MUXER_OUTPUT_MPEG_4)
        try {
            if (format.containsKey(MediaFormat.KEY_ROTATION)) muxer.setOrientationHint(format.getInteger(MediaFormat.KEY_ROTATION))
            val out = muxer.addTrack(format)
            muxer.start()
            var b = ByteBuffer.allocateDirect(1 shl 20)
            val info = MediaCodec.BufferInfo()
            while (source.sampleTime >= 0) {
                if (source.sampleSize > b.capacity()) b = ByteBuffer.allocateDirect(source.sampleSize.toInt())
                info.set(0, source.readSampleData(b, 0), source.sampleTime, source.sampleFlags and MediaExtractor.SAMPLE_FLAG_SYNC)
                muxer.writeSampleData(out, b, info)
                source.advance()
            }
            muxer.stop()
        } finally {
            muxer.release()
        }
    } finally {
        source.release()
    }
    RandomAccessFile(to, "rw").use { stampTime(it, at) }
}

/** Bộ ghi của Android luôn đề giờ lúc chép, trong khi có đoạn mãi hôm sau mới lấy về được. */
private fun stampTime(f: RandomAccessFile, at: Long) {
    val moov = findBox(f, 0, f.length(), "moov") ?: return
    val mvhd = findBox(f, moov.first, moov.second, "mvhd") ?: return
    f.seek(mvhd.first)
    if (f.readInt() != 0) return // bản 1 dùng số 64 bit, Android không ghi loại này
    val since1904 = (at / 1000 + 2_082_844_800L).toInt()
    f.writeInt(since1904)
    f.writeInt(since1904)
}

/** Trả chỗ bắt đầu và kết thúc phần ruột của khối. */
private fun findBox(f: RandomAccessFile, start: Long, end: Long, name: String): Pair<Long, Long>? {
    var p = start
    while (p + 8 <= end) {
        f.seek(p)
        var size = f.readInt().toLong() and 0xffffffffL
        val type = ByteArray(4).also(f::readFully).toString(Charsets.US_ASCII)
        val head = if (size == 1L) 16 else 8
        if (size == 1L) size = f.readLong()
        if (size < head) return null
        if (type == name) return p + head to p + size
        p += size
    }
    return null
}
