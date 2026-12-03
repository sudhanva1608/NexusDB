import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'

type BucketRates = {at:string; Reads:number; Writes:number; SQL:number}

export default function ThroughputChart({chart}:{chart:BucketRates[]}) {
  return <ResponsiveContainer width="100%" height={220}><LineChart data={chart} margin={{top:8,right:20,left:0,bottom:5}}>
          <CartesianGrid stroke="var(--border)" vertical={false}/><XAxis dataKey="at" minTickGap={40} tick={{fill:'var(--text-secondary)',fontSize:10}}/><YAxis width={40} tick={{fill:'var(--text-secondary)',fontSize:10}}/>
          <Tooltip contentStyle={{background:'var(--panel)',borderColor:'var(--border)'}}/>
          {(['Reads','Writes','SQL'] as const).map((name,i)=><Line key={name} type="stepAfter" dataKey={name} stroke={['var(--accent)','var(--amber)','var(--blue)'][i]} strokeWidth={2} dot={chart.length===1} isAnimationActive={false}/>)}
        </LineChart></ResponsiveContainer>
}
