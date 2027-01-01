package dev.mygo

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.graphics.BitmapFactory
import android.graphics.drawable.Icon
import android.media.AudioManager
import android.media.AudioRecordingConfiguration
import android.net.Uri
import android.os.Build
import android.os.IBinder
import android.util.Base64
import android.util.Log
import org.json.JSONObject

/** The app's notifications (internal/osnotice): each named by its ID, its keys told to Go. */
object Notices {
    private const val ASKS = "asks"
    private const val TOLD = "told"
    private const val KEPT = "kept"

    /** Go hears the keys: false in a process the system started for one, with no app in it. */
    private var open = false
    private var asked = false
    private var keptText = ""
    private var voiceText = ""
    private var kept = false // the app is to go on out of sight, to notify
    var talking = false // a page records (Voice)
        private set
    private lateinit var icon: Icon

    private val app: Context get() = PluginHost.context
    private val manager get() = app.getSystemService(NotificationManager::class.java)

    /** The kinds as the system's settings list them, and the picture in the status bar. */
    fun open(args: JSONObject) {
        val png = Base64.decode(args.getString("icon"), Base64.DEFAULT)
        icon = Icon.createWithBitmap(BitmapFactory.decodeByteArray(png, 0, png.size))
        keptText = args.getString("keptText")
        voiceText = args.getString("voiceText")
        manager.createNotificationChannels(
            listOf(
                NotificationChannel(ASKS, args.getString("asks"), NotificationManager.IMPORTANCE_HIGH),
                NotificationChannel(TOLD, args.getString("told"), NotificationManager.IMPORTANCE_HIGH),
                NotificationChannel(KEPT, args.getString("kept"), NotificationManager.IMPORTANCE_LOW).apply { setShowBadge(false) },
            )
        )
        open = true
    }

    fun allowed() = manager.areNotificationsEnabled()

    private fun openApp(id: String?): PendingIntent {
        val i = Intent(app, MyGoActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP)
        // As MyGo's own say they are pressed (MyGoActivity.openIntent).
        if (id != null) i.setData(Uri.fromParts("notice", id, null)).putExtra("mygo.notification", id)
        return PendingIntent.getActivity(app, 0, i, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    fun show(args: JSONObject) {
        val id = args.getString("id")
        val text = args.getString("body")
        val b = Notification.Builder(app, if (args.getBoolean("ask")) ASKS else TOLD)
            .setSmallIcon(icon)
            .setContentTitle(args.getString("title"))
            .setContentText(text)
            .setSubText(args.getString("subtitle"))
            .setStyle(Notification.BigTextStyle().bigText(text))
            .setContentIntent(openApp(id))
            .setAutoCancel(true)
            .setOnlyAlertOnce(true)
        args.optString("face").takeIf { it.isNotEmpty() }?.let {
            val f = Base64.decode(it, Base64.DEFAULT)
            BitmapFactory.decodeByteArray(f, 0, f.size)?.let(b::setLargeIcon)
        }
        val keys = args.optJSONArray("keys")
        for (n in 0 until (keys?.length() ?: 0)) {
            val k = keys!!.getJSONObject(n)
            val press = Intent(app, NoticeKeys::class.java).setData(Uri.fromParts("notice", id, k.getString("id")))
            val pi = PendingIntent.getBroadcast(app, 0, press, PendingIntent.FLAG_IMMUTABLE)
            b.addAction(Notification.Action.Builder(null as Icon?, k.getString("label"), pi).build())
        }
        manager.notify(id, 0, b.build())
    }

    fun remove(id: String) = manager.cancel(id, 0)

    fun pressed(at: Uri) {
        if (!open) return // nobody to answer: it stays, and pressed itself opens the app
        val id = at.schemeSpecificPart
        remove(id)
        PluginHost.emit("iridium", "notice", JSONObject().put("id", id).put("key", at.fragment))
    }

    /** Has the system keep the app running out of sight, or no more; first asks for the right to notify. */
    fun keep(on: Boolean) {
        if (!open) return
        if (on && !allowed() && !asked && Build.VERSION.SDK_INT >= 33 && PluginHost.activity != null) {
            asked = true
            PluginHost.requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS)) { keep(on) }
            return
        }
        kept = on && allowed()
        stand()
    }

    /** A page records, or no more. */
    fun talk(on: Boolean) {
        if (!open || talking == on) return
        talking = on
        stand()
    }

    private fun stand() {
        val i = Intent(app, KeepService::class.java)
        if (!kept && !talking) {
            app.stopService(i)
            return
        }
        KeepService.up?.let { return it.show(talking) }
        try {
            app.startForegroundService(i)
        } catch (e: IllegalStateException) {
            Log.w("iridium", "not kept running", e) // out of sight already: tried again in front
        }
    }

    fun standing(): Notification = Notification.Builder(app, KEPT)
        .setSmallIcon(icon)
        .setContentTitle(if (talking) voiceText else keptText)
        .setContentIntent(openApp(null))
        .setOngoing(true)
        .build()
}

/** A key of a notification, pressed. */
class NoticeKeys : BroadcastReceiver() {
    override fun onReceive(c: Context, i: Intent) {
        i.data?.let(Notices::pressed)
    }
}

/**
 * Android silences the microphone of an app out of sight, unless it has a service of the kind
 * that records, started in front. From a page asking for the microphone until nothing records,
 * the service kept is one.
 */
object Voice {
    private var hears: AudioManager.AudioRecordingCallback? = null

    fun asked() {
        if (hears != null) return
        val audio = PluginHost.context.getSystemService(AudioManager::class.java)
        val h = object : AudioManager.AudioRecordingCallback() {
            override fun onRecordingConfigChanged(all: List<AudioRecordingConfiguration>) {
                Notices.talk(all.isNotEmpty())
                if (all.isEmpty()) {
                    audio.unregisterAudioRecordingCallback(this)
                    hears = null
                }
            }
        }
        hears = h
        audio.registerAudioRecordingCallback(h, null)
    }
}

/** While it is up, the app runs out of sight and hears its Iridiums. */
class KeepService : Service() {
    private var mic: Boolean? = null

    override fun onBind(i: Intent?): IBinder? = null

    override fun onStartCommand(i: Intent?, flags: Int, id: Int): Int {
        up = this
        show(Notices.talking)
        return START_NOT_STICKY // the process gone, so is Go: started again there would be nothing to run
    }

    fun show(talking: Boolean) {
        if (mic == talking) return
        mic = talking
        val keep = if (Build.VERSION.SDK_INT >= 34) ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE else 0
        try {
            stand(if (talking && Build.VERSION.SDK_INT >= 30) keep or ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE else keep)
        } catch (e: SecurityException) {
            Log.w("iridium", "not heard out of sight", e) // the recording began there: not let to
            stand(keep)
        }
    }

    private fun stand(types: Int) {
        if (Build.VERSION.SDK_INT >= 29) startForeground(1, Notices.standing(), types) else startForeground(1, Notices.standing())
    }

    override fun onDestroy() {
        up = null
        super.onDestroy()
    }

    companion object {
        var up: KeepService? = null
    }
}
