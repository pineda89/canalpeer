package com.canalpeer.tv

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.ColorFilter
import android.graphics.Paint
import android.graphics.PixelFormat
import android.graphics.RectF
import android.graphics.drawable.Drawable
import android.os.Handler
import android.os.Looper
import android.util.LruCache
import android.widget.ImageView
import java.util.WeakHashMap
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors
import java.util.concurrent.Future
import mobile.Mobile

/** Channel logos for recycled rows: the core fetches and keeps them on disk, this keeps small bitmaps in memory. */
object Logos {
    private const val SIZE = 96 // px, about a row's logo on a 1080p TV
    private val pool = Executors.newFixedThreadPool(3)
    private val main = Handler(Looper.getMainLooper())
    private val cache = object : LruCache<String, Bitmap>((Runtime.getRuntime().maxMemory() / 8 / 1024).toInt()) {
        override fun sizeOf(key: String, value: Bitmap) = value.byteCount / 1024
    }
    private val failed: MutableSet<String> = ConcurrentHashMap.newKeySet() // not an image: the initial stays
    // Main thread only. One fetch per URL however many rows show it: offline, each would wait its full timeout on the pool.
    private val pending = HashMap<String, Pair<Future<*>, MutableSet<ImageView>>>()
    private val waitingOn = WeakHashMap<ImageView, String>()

    /** Shows url's logo in view, the name's initial until it loads or when there is none. */
    fun into(view: ImageView, url: String, name: String) {
        // A recycled row: its old logo is not wanted any more, and nobody else waiting means no fetch.
        waitingOn.remove(view)?.let { old ->
            pending[old]?.let { (f, views) ->
                views.remove(view)
                if (views.isEmpty()) {
                    f.cancel(false)
                    pending.remove(old)
                }
            }
        }
        view.tag = url
        cache.get(url)?.let { view.setImageBitmap(it); return }
        view.setImageDrawable(Initial(name))
        if (url.isEmpty() || url in failed) return
        val dir = view.context.cacheDir.absolutePath
        waitingOn[view] = url
        pending[url]?.let { it.second.add(view); return }
        val views = mutableSetOf(view)
        pending[url] = pool.submit {
            // A failed download is the core's to remember (a 4xx) or retry (offline).
            val bytes = try { Mobile.logo(dir, url) } catch (e: Exception) { null }
            // A decode that throws (out of memory) is not remembered and still clears pending below: tried again later.
            var threw = false
            val bmp = try { bytes?.let(::decode) } catch (e: Throwable) { threw = true; null }
            if (bmp == null) { if (bytes != null && !threw) failed.add(url) } else cache.put(url, bmp)
            main.post {
                if (pending[url]?.second === views) pending.remove(url)
                for (v in views) {
                    if (waitingOn[v] == url) waitingOn.remove(v)
                    if (bmp != null && v.tag == url) v.setImageBitmap(bmp)
                }
            }
        } to views
    }

    private fun decode(bytes: ByteArray): Bitmap? {
        val o = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, o)
        var sample = 1
        while (maxOf(o.outWidth, o.outHeight) / (sample * 2) >= SIZE) sample *= 2
        return BitmapFactory.decodeByteArray(bytes, 0, bytes.size, BitmapFactory.Options().apply { inSampleSize = sample })
    }

    // The first letter or digit of the name on a quiet tile, where a list gives no logo.
    private class Initial(name: String) : Drawable() {
        private val letter = name.firstOrNull { it.isLetterOrDigit() }?.uppercase() ?: "·"
        private val bg = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = 0x30ffffff }
        private val fg = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = 0xffadb4be.toInt(); textAlign = Paint.Align.CENTER; isFakeBoldText = true }

        override fun draw(c: Canvas) {
            val b = bounds
            val r = b.height() * 0.15f
            c.drawRoundRect(RectF(b), r, r, bg)
            fg.textSize = b.height() * 0.6f
            c.drawText(letter, b.exactCenterX(), b.exactCenterY() - (fg.descent() + fg.ascent()) / 2, fg)
        }

        override fun setAlpha(alpha: Int) {}
        override fun setColorFilter(cf: ColorFilter?) {}
        @Deprecated("Drawable API") override fun getOpacity() = PixelFormat.TRANSLUCENT
    }
}
