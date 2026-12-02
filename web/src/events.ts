import {useEffect,useRef} from 'react'

export type EventPacket={topic:string;data:unknown}

export function useEvents(enabled:boolean,topics:string[],receive:(event:EventPacket)=>void){
  const current=useRef({topics,receive})
  current.current={topics,receive}
  const socket=useRef<WebSocket|null>(null)
  const signature=topics.join('\0')
  useEffect(()=>{
    if(!enabled)return
    let disposed=false
    let timer=0
    let attempt=0
    const connect=()=>{
      const ws=new WebSocket((location.protocol==='https:'?'wss:':'ws:')+'//'+location.host+'/api/v1/ws/events')
      socket.current=ws
      ws.onopen=()=>{
        attempt=0
        ws.send(JSON.stringify({topics:current.current.topics}))
      }
      ws.onmessage=event=>{
        try {
          const packet=JSON.parse(event.data) as EventPacket
          if(packet.topic==='account')ws.send(JSON.stringify({topics:current.current.topics}))
          current.current.receive(packet)
        }catch{ /* A failed event leaves the current view intact. */ }
      }
      ws.onclose=()=>{
        if(socket.current===ws)socket.current=null
        if(!disposed)timer=window.setTimeout(connect,Math.min(15_000,500*2**attempt++))
      }
    }
    connect()
    const refresh=window.setInterval(()=>{
      const ws=socket.current
      if(ws?.readyState===WebSocket.OPEN)ws.send(JSON.stringify({topics:current.current.topics}))
    },24_000)
    return ()=>{
      clearInterval(refresh)
      disposed=true
      clearTimeout(timer)
      socket.current?.close()
      socket.current=null
    }
  },[enabled])
  useEffect(()=>{
    const ws=socket.current
    if(ws?.readyState===WebSocket.OPEN)ws.send(JSON.stringify({topics}))
  },[signature])
}
