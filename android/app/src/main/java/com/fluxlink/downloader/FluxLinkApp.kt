package com.fluxlink.downloader

import android.app.Application

class FluxLinkApp : Application() {
    override fun onCreate() {
        super.onCreate()
        Notifications.createChannels(this)
    }
}
