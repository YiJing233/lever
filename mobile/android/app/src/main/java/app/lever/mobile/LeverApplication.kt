package app.lever.mobile

import android.app.Application
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import app.lever.mobile.core.NetworkMonitor
import app.lever.mobile.store.LeverStore

class LeverApplication : Application() {
    lateinit var store: LeverStore
        private set

    private var networkMonitor: NetworkMonitor? = null

    override fun onCreate() {
        super.onCreate()
        store = LeverStore(this)
        store.bootstrap()

        networkMonitor = NetworkMonitor(this) { connected, _ ->
            store.onNetworkChanged(connected)
        }.also { it.start() }

        ProcessLifecycleOwner.get().lifecycle.addObserver(
            object : DefaultLifecycleObserver {
                override fun onStart(owner: LifecycleOwner) {
                    store.onAppForeground()
                }

                override fun onStop(owner: LifecycleOwner) {
                    store.onAppBackground()
                }
            },
        )
    }
}
