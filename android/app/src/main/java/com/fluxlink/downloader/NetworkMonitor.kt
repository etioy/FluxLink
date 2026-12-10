package com.fluxlink.downloader

import admmobile.Admmobile
import admmobile.DNSResolver
import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.telephony.TelephonyManager
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * Tells the Go engine which networks the phone has (Wi-Fi, mobile data,
 * USB/Ethernet…). Go can't enumerate Android networks itself, and binds each
 * download connection to a network by its handle.
 *
 * When "Combine connections" is on, it also asks Android to keep mobile data
 * connected while Wi-Fi is up (Android normally turns it off), so downloads
 * can use both at once.
 */
object NetworkMonitor {
    private lateinit var cm: ConnectivityManager
    private var telephony: TelephonyManager? = null
    private val caps = ConcurrentHashMap<Network, NetworkCapabilities>()
    private val props = ConcurrentHashMap<Network, LinkProperties>()
    private val generations = mutableMapOf<Network, Long>()
    private val observedNetworks = mutableSetOf<Network>()
    private val blocked = mutableSetOf<Network>()
    private var generation = 0L
    private var lastSnapshot = ""
    private var lastCellularObservation = ""
    private var cellularRequest: ConnectivityManager.NetworkCallback? = null
    private var requestedNetwork: Network? = null
    private val main = Handler(Looper.getMainLooper())
    private var transferActive = false
    private var cellularAllowed = false
    private val releaseIdleRequest = Runnable {
        synchronized(this) {
            if (!transferActive) updateCellularRequest(false)
        }
    }
    @Volatile
    private var started = false
    private var ready = CountDownLatch(1)

    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) = synchronized(this@NetworkMonitor) {
            observedNetworks.add(network)
            remember(network)
            Log.d("FluxLink", "Network available: ${network.networkHandle}")
            push()
        }

        override fun onCapabilitiesChanged(network: Network, nc: NetworkCapabilities) = synchronized(this@NetworkMonitor) {
            observedNetworks.add(network)
            remember(network)
            caps[network] = nc
            push()
        }

        override fun onLinkPropertiesChanged(network: Network, lp: LinkProperties) = synchronized(this@NetworkMonitor) {
            observedNetworks.add(network)
            remember(network)
            props[network] = lp
            push()
        }

        override fun onBlockedStatusChanged(network: Network, isBlocked: Boolean) = synchronized(this@NetworkMonitor) {
            if (network !in generations) return@synchronized
            val changed = if (isBlocked) blocked.add(network) else blocked.remove(network)
            if (changed) generations[network] = ++generation
            push()
        }

        override fun onLost(network: Network) = synchronized(this@NetworkMonitor) {
            observedNetworks.remove(network)
            forgetIfUnobserved(network)
            Log.d("FluxLink", "Network lost: ${network.networkHandle}")
            push()
        }
    }

    @Synchronized
    fun start(context: Context) {
        if (started) return
        cm = context.applicationContext.getSystemService(ConnectivityManager::class.java)
        telephony = context.applicationContext.getSystemService(TelephonyManager::class.java)
        Admmobile.setDNSResolver(object : DNSResolver {
            override fun resolve(handle: Long, generation: Long, host: String): String {
                val network = synchronized(this@NetworkMonitor) {
                    generations.entries.firstOrNull { (network, current) ->
                        network.networkHandle == handle && current == generation && network !in blocked
                    }?.key
                } ?: return ""
                return try {
                    network.getAllByName(host).mapNotNull { it.hostAddress }.joinToString(" ")
                } catch (_: java.net.UnknownHostException) {
                    Log.d("FluxLink", "Network DNS lookup failed on handle $handle")
                    ""
                }
            }
        })
        val req = NetworkRequest.Builder()
            .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .removeCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            .build()
        cm.registerNetworkCallback(req, callback)
        cm.registerDefaultNetworkCallback(object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) = defaultChanged()
            override fun onLost(network: Network) = defaultChanged()
        })
        started = true
        push()
    }

    @Synchronized private fun defaultChanged() = push()

    /** Callback ordering is not a contract: retain a network as soon as any
     * callback supplies useful information, then complete its snapshot from
     * ConnectivityManager. This is important for requested cellular routes,
     * whose callback is separate from the passive callback. */
    private fun remember(network: Network) {
        if (network !in generations) generations[network] = ++generation
        if (!caps.containsKey(network)) cm.getNetworkCapabilities(network)?.let { caps[network] = it }
        if (!props.containsKey(network)) cm.getLinkProperties(network)?.let { props[network] = it }
    }

    private fun forgetIfUnobserved(network: Network) {
        if (network in observedNetworks || network == requestedNetwork) return
        generations.remove(network)
        caps.remove(network)
        props.remove(network)
        blocked.remove(network)
    }

    // Refresh settings changed in the system shade without waking a radio.
    @Synchronized fun refreshObservation() {
        if (started) push()
    }

    fun awaitReady(timeoutMs: Long = 2000): Boolean = ready.await(timeoutMs, TimeUnit.MILLISECONDS)

    /** Keep one request across route loss, handovers and nearby downloads. */
    @Synchronized
    fun setNetworkPolicy(enabled: Boolean, cellularConsent: Boolean) {
        if (!started) return
        cellularAllowed = enabled && cellularConsent
        // Acquire before the first job is scheduled. Waiting for the active
        // callback is too late: Go selects routes while starting the probe.
        updateCellularRequest(cellularAllowed)
        push()
    }

    @Synchronized
    fun setTransferActive(active: Boolean) {
        transferActive = active
        main.removeCallbacks(releaseIdleRequest)
        if (active) updateCellularRequest(cellularAllowed)
        else {
            main.postDelayed(releaseIdleRequest, 20_000)
            push()
        }
    }

    private fun updateCellularRequest(shouldRequestCellular: Boolean) {
        if (shouldRequestCellular && cellularRequest == null) {
            val cb = object : ConnectivityManager.NetworkCallback() {
                override fun onAvailable(network: Network) {
                    synchronized(this@NetworkMonitor) {
                        if (cellularRequest !== this) return
                        val previous = requestedNetwork
                        requestedNetwork = network
                        if (previous != null) forgetIfUnobserved(previous)
                        remember(network)
                        Log.d("FluxLink", "Cellular route acquired: ${network.networkHandle}")
                        push()
                    }
                }
                override fun onCapabilitiesChanged(network: Network, nc: NetworkCapabilities) {
                    synchronized(this@NetworkMonitor) {
                        if (cellularRequest !== this || network != requestedNetwork) return
                        remember(network)
                        caps[network] = nc
                        push()
                    }
                }
                override fun onLinkPropertiesChanged(network: Network, lp: LinkProperties) {
                    synchronized(this@NetworkMonitor) {
                        if (cellularRequest !== this || network != requestedNetwork) return
                        remember(network)
                        props[network] = lp
                        push()
                    }
                }
                override fun onBlockedStatusChanged(network: Network, isBlocked: Boolean) {
                    synchronized(this@NetworkMonitor) {
                        if (cellularRequest === this && network == requestedNetwork)
                            callback.onBlockedStatusChanged(network, isBlocked)
                    }
                }
                override fun onLost(network: Network) {
                    synchronized(this@NetworkMonitor) {
                        if (cellularRequest !== this || network != requestedNetwork) return
                        requestedNetwork = null
                        forgetIfUnobserved(network)
                        Log.d("FluxLink", "Cellular route lost: ${network.networkHandle}")
                        push()
                    }
                }
            }
            try {
                cm.requestNetwork(
                    NetworkRequest.Builder()
                        .addTransportType(NetworkCapabilities.TRANSPORT_CELLULAR)
                        .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                        .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_RESTRICTED)
                        .build(),
                    cb,
                )
                cellularRequest = cb
                Log.d("FluxLink", "Cellular network requested")
            } catch (e: Exception) {
                Log.w("FluxLink", "could not keep mobile data up", e)
            }
        } else if (!shouldRequestCellular) {
            cellularRequest?.let { runCatching { cm.unregisterNetworkCallback(it) } }
            cellularRequest = null
            val previous = requestedNetwork
            requestedNetwork = null
            if (previous != null) forgetIfUnobserved(previous)
        }
        push()
    }

    private fun push() {
        val arr = JSONArray()
        val default = cm.activeNetwork
        val networks = (generations.keys + listOfNotNull(default)).sortedBy { it.networkHandle }
        for (network in networks) {
            val nc = caps[network] ?: if (network == default) cm.getNetworkCapabilities(network) else null
            val lp = props[network]
            val kind = when {
                nc?.hasTransport(NetworkCapabilities.TRANSPORT_VPN) == true -> "vpn"
                nc?.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) == true -> "wifi"
                nc?.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) == true -> "cellular"
                nc?.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) == true -> "ethernet"
                Build.VERSION.SDK_INT >= 31 && nc?.hasTransport(NetworkCapabilities.TRANSPORT_USB) == true -> "usb"
                else -> "other"
            }
            val iface = lp?.interfaceName ?: ""
            val label = when (kind) {
                "wifi" -> "Wi-Fi"
                "cellular" -> "Mobile data"
                "ethernet" -> "Ethernet"
                "usb" -> "USB"
                "vpn" -> "VPN"
                else -> "Network"
            } + if (iface.isNotEmpty()) " ($iface)" else ""
            val addrs = JSONArray()
            lp?.linkAddresses?.forEach { la ->
                val a = la.address
                if (!a.isLoopbackAddress && !a.isLinkLocalAddress) addrs.put(a.hostAddress)
            }
            val dns = JSONArray()
            lp?.dnsServers?.forEach { dns.put(it.hostAddress) }
            val state = when {
                network in blocked || kind == "vpn" -> "policy-blocked"
                nc == null || lp == null -> "connecting"
                addrs.length() == 0 || dns.length() == 0 -> "unavailable"
                nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_CAPTIVE_PORTAL) -> "unavailable"
                Build.VERSION.SDK_INT >= 28 && !nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_SUSPENDED) -> "unavailable"
                !nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED) &&
                    kind == "cellular" && network == requestedNetwork && cellularAllowed && transferActive &&
                    nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET) &&
                    nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_RESTRICTED) -> "requested"
                !nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED) -> "available"
                else -> "connected"
            }
            arr.put(
                JSONObject()
                    .put("id", "net-${network.networkHandle}")
                    .put("name", iface)
                    .put("label", label)
                    .put("kind", kind)
                    .put("handle", network.networkHandle)
                    .put("generation", generations[network] ?: 0L)
                    .put("state", state)
                    .put("default", network == default)
                    .put("addrs", addrs)
                    .put("dnsServers", dns),
            )
        }
        val snapshot = arr.toString()
        val cellular = cellularObservation()
        if (snapshot == lastSnapshot && cellular == lastCellularObservation) return
        runCatching { Admmobile.setNetworkSnapshot(snapshot, cellular) }
            .onSuccess {
                lastSnapshot = snapshot
                lastCellularObservation = cellular
                ready.countDown()
            }
            .onFailure { Log.w("FluxLink", "could not update links") }
    }

    private fun cellularObservation(): String {
        val phone = telephony
        // This only observes Android's data setting. Connectivity callbacks
        // alone provide evidence of an actual available cellular network.
        val enabled = runCatching { phone?.isDataEnabled }.getOrNull()
        if (enabled == false) return "disconnected"
        if (Build.VERSION.SDK_INT >= 31 && enabled == true &&
            runCatching { phone?.isDataConnectionAllowed }.getOrNull() == false
        ) return "policy-blocked"
        if (cellularRequest != null && transferActive) return "connecting"
        return if (enabled == true) "standby" else "unknown"
    }
}
