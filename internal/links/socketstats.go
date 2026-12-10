package links

// SocketStats reports local TCP observations. Outbound retransmissions do not
// represent retransmissions by the download server.
type SocketStats struct {
	RTTMicros               uint32 `json:"rttMicros"`
	ReceiveSpace            uint32 `json:"receiveSpace"`
	ReceiveBuffer           int    `json:"receiveBuffer"`
	OutboundRetransmissions uint32 `json:"outboundRetransmissions"`
}
