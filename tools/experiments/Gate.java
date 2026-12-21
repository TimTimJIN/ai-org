class Gate {
    public static void main(String[] args) throws Exception {
        byte[] s = System.in.readAllBytes();
        for(int i=0; i<s.length; i++) {
            int x=s[i];
            s[i]=(byte)((x&1)==0 ? 48 : (x&2)==0 ? 49 : (x&4)!=0 ? 50 : 48);
        }
        System.out.write(s);
        System.out.flush();
    }
}
