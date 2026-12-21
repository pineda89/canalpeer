package com.canalpeer.tv

import android.Manifest
import android.annotation.SuppressLint
import android.app.Activity
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.util.Log
import android.widget.Toast
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import kotlin.concurrent.thread
import mobile.Mobile
import mobile.Options

private const val TAG = "canalpeer"

/**
 * Engine mode: the core listens on 127.0.0.1:6878 as the official AceStream engine
 * would, so list apps (OTT Navigator) play channels through CanalPeer with their own
 * player. Runs under a notification with Turn off while the setting is on; the locks
 * are held only while a channel plays, so an idle engine costs no battery.
 *
 * The service only says whether the engine is wanted. One worker thread, shared by
 * every instance, starts and stops it in order: a quick Off, On, Off, On can never
 * land a stop after the last start.
 */
class EngineService : Service() {
    private var gen = 0 // this instance's wish, once started; main thread

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        Mobile.setUpload(uploadLevel) // the engine can run with no activity open
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_TURN_OFF) { // from the notification: the setting follows
            engineOn = false
            changed()
            stopSelf()
            return START_NOT_STICKY
        }
        if (Build.VERSION.SDK_INT >= 26) getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(CHANNEL, getString(R.string.engine), NotificationManager.IMPORTANCE_LOW))
        // Again on every start: posts the notification anew, refused before notifications were allowed.
        ServiceCompat.startForeground(this, ONGOING, ongoing(this),
            if (Build.VERSION.SDK_INT >= 29) ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK else 0)
        current = this
        if (gen == 0) {
            gen = ++gens
            want(gen)
        }
        if (worker == null) worker = thread(name = "engine", isDaemon = true) { work(applicationContext) }
        return START_NOT_STICKY // the app starts it again when opened
    }

    override fun onDestroy() {
        if (current === this) current = null
        if (gen != 0 && wanted == gen) want(0)
        super.onDestroy()
    }

    companion object {
        private const val CHANNEL = "engine"
        private const val ONGOING = 3 // DlnaSendService has 1 and 2
        private const val ACTION_TURN_OFF = "turn_off"

        private val main = Handler(Looper.getMainLooper())
        @Suppress("PLATFORM_CLASS_MAPPED_TO_KOTLIN") private val signal = java.lang.Object() // wait/notify
        @Volatile private var wanted = 0 // the gen of the instance that wants the engine; 0: off
        private var gens = 0 // main thread
        private var worker: Thread? = null // main thread; lives as long as the process
        private var current: EngineService? = null // main thread

        private fun want(g: Int) = synchronized(signal) {
            wanted = g
            signal.notifyAll()
        }

        // Released on the next idle look or with the engine: no timeout, a channel plays for hours.
        @SuppressLint("Wakelock", "WakelockTimeout")
        private fun work(app: Context) {
            var started = false
            var given = 0 // a gen whose engine failed or was lost: not retried
            var wake: PowerManager.WakeLock? = null
            var wifi: WifiManager.WifiLock? = null
            var allowed = false
            fun unlock() {
                wake?.release()
                wifi?.release()
                wake = null
                wifi = null
            }
            while (true) {
                val g = wanted
                var step = EngineStep.NONE
                try {
                    val s = if (started) Mobile.engineStatus() else null
                    step = engineStep(g != 0 && g != given, started, s?.running == true, s?.id?.isNotEmpty() == true, wake != null)
                    when (step) {
                        EngineStep.START -> try {
                            Mobile.startEngine(Options().apply {
                                cacheDir = app.cacheDir.absolutePath
                                dataDir = app.historyDir()
                            })
                            started = true
                            allowed = app.notificationsAllowed()
                        } catch (e: Exception) { // the official engine (or anything else) holds the port
                            Log.e(TAG, "engine start failed", e)
                            given = g
                            ended(app, g, busy = true)
                        }
                        EngineStep.STOP, EngineStep.LOST -> {
                            Mobile.stopEngine()
                            started = false
                            unlock()
                            if (step == EngineStep.LOST) {
                                Log.w(TAG, "engine stopped by itself")
                                given = g
                                ended(app, g, busy = false)
                            }
                        }
                        EngineStep.LOCK -> {
                            wake = app.getSystemService(PowerManager::class.java)
                                ?.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "canalpeer:engine")?.apply { acquire() }
                            @Suppress("DEPRECATION") // LOW_LATENCY (29+) is for foreground apps; this one is a service
                            wifi = app.getSystemService(WifiManager::class.java)
                                ?.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "canalpeer-engine")?.apply { acquire() }
                        }
                        EngineStep.UNLOCK -> unlock()
                        EngineStep.NONE -> {}
                    }
                    // Allowed after the start (the setting's own prompt): the notification shows only once posted again.
                    if (started && !allowed && app.notificationsAllowed()) {
                        allowed = true
                        app.getSystemService(NotificationManager::class.java).notify(ONGOING, ongoing(app))
                    }
                } catch (e: Exception) { // anything else from the core: the engine goes, the service ends
                    Log.e(TAG, "engine failed", e)
                    try {
                        Mobile.stopEngine()
                    } catch (e: Exception) {
                    }
                    started = false
                    unlock()
                    given = g
                    ended(app, g, busy = false)
                    step = EngineStep.NONE
                }
                if (step != EngineStep.NONE) continue // look again at once
                synchronized(signal) {
                    if (wanted != g) return@synchronized // changed meanwhile
                    if (started) signal.wait(3000) else signal.wait() // idle and off: sleeps until wanted
                }
            }
        }

        // The setting goes Off with the engine, so it never claims one that is not there.
        private fun ended(app: Context, g: Int, busy: Boolean) = main.post {
            val s = current
            if (s == null || s.gen != g) return@post // already stopped, or another instance wants it now
            app.engineOn = false
            changed()
            if (busy) Toast.makeText(app, R.string.engine_port_busy, Toast.LENGTH_LONG).show()
            s.stopSelf()
        }

        private fun ongoing(c: Context): Notification {
            val off = PendingIntent.getService(c, 0, Intent(c, EngineService::class.java).setAction(ACTION_TURN_OFF),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            return NotificationCompat.Builder(c, CHANNEL)
                .setSmallIcon(R.drawable.mark)
                .setContentTitle(c.getString(R.string.engine_notif))
                .setContentIntent(PendingIntent.getActivity(c, 0, Intent(c, MainActivity::class.java),
                    PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
                .setOngoing(true)
                .addAction(0, c.getString(R.string.engine_turn_off), off)
                .build()
        }

        private val listeners = mutableSetOf<() -> Unit>()

        /** [l] runs (main thread) when the setting changed behind the settings panel. */
        fun observe(l: () -> Unit) { listeners += l }
        fun unobserve(l: () -> Unit) { listeners -= l }

        private fun changed() = listeners.toList().forEach { it() }

        /** Starts the engine, or shows its notification again. Call from the foreground. [ask]: for notifications (13+). */
        fun start(activity: Activity, ask: Boolean = false) {
            // A refusal does not stop the engine: it runs without its notification.
            if (ask && !activity.notificationsAllowed()) activity.requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 2)
            ContextCompat.startForegroundService(activity, Intent(activity, EngineService::class.java))
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, EngineService::class.java))
        }

        private fun Context.notificationsAllowed() = Build.VERSION.SDK_INT < 33 ||
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
    }
}
