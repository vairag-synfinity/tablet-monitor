package com.vairag.tabletmonitor;

import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.nio.charset.StandardCharsets;
import java.util.Collections;

/**
 * Announces the tablet on the local network every 2 s so the computer apps can
 * find it without typing an IP: UDP broadcast to port 8444,
 * payload "TABMON1 &lt;port&gt; &lt;name&gt;". Contains no secrets; pairing protects access.
 */
class Beacon extends Thread {
    static final int PORT = 8444;
    private final String payload;
    private volatile boolean stopped;

    Beacon(int serverPort, String name) {
        super("beacon");
        setDaemon(true);
        payload = "TABMON1 " + serverPort + " " + name.replace(' ', '_');
    }

    void shutdown() { stopped = true; interrupt(); }

    @Override
    public void run() {
        byte[] data = payload.getBytes(StandardCharsets.UTF_8);
        try (DatagramSocket sock = new DatagramSocket()) {
            sock.setBroadcast(true);
            while (!stopped) {
                for (NetworkInterface ni : Collections.list(NetworkInterface.getNetworkInterfaces())) {
                    if (!ni.isUp() || ni.isLoopback()) continue;
                    for (InterfaceAddress ia : ni.getInterfaceAddresses()) {
                        InetAddress bc = ia.getBroadcast();
                        if (bc == null) continue;
                        try { sock.send(new DatagramPacket(data, data.length, bc, PORT)); } catch (Exception ignored) { }
                    }
                }
                Thread.sleep(2000);
            }
        } catch (Exception ignored) { }
    }
}
