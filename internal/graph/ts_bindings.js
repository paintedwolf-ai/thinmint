// Trusted compiler, synthetic file names, and a closed in-memory host.
// Ask the checker to follow lexical aliases without resolving external modules.
const ts = require(process.argv[1]);
const files = JSON.parse(require("node:fs").readFileSync(0, "utf8"));
const result = [];
for (const {lang,source} of files) {
  const name = "/unit."+lang;
  const file = ts.createSourceFile(name, source, ts.ScriptTarget.Latest, true);
  const host = {
    getSourceFile: p=> p===name ? file : undefined, getDefaultLibFileName: ()=>"",
    fileExists: p=> p===name, readFile: p=> p===name ? source : undefined,
    getCurrentDirectory: ()=>"/", getCanonicalFileName: p=>p,
    useCaseSensitiveFileNames: ()=>true, getNewLine: ()=>"\n",
    writeFile: ()=>{ throw Error("no emit") }
  };
  const program = ts.createProgram([name], {noLib:true, types:[],noResolve:true,noEmit:true,
    allowJs:true,checkJs:true,jsx:ts.JsxEmit.Preserve},host);
  const checker = program.getTypeChecker();
  function binding(expr,depth=0) {
    if(!expr || depth>8) return;
    if(ts.isParenthesizedExpression(expr)||ts.isAsExpression(expr)||ts.isNonNullExpression(expr)) return binding(expr.expression,depth+1);
    if(ts.isPropertyAccessExpression(expr)) {
      const base=binding(expr.expression,depth+1);
      if(base && base.namespace) return {name:base.name+"."+expr.name.text};
      return;
    }
    if(!ts.isIdentifier(expr)) return;
    const sym = checker.getSymbolAtLocation(expr);
    if(sym?.declarations?.length!==1) return;
    const d=sym.declarations[0];
    if(ts.isImportSpecifier(d)||ts.isImportClause(d)||ts.isNamespaceImport(d)){
      if(d.isTypeOnly||d.parent?.parent?.isTypeOnly) return;
      return {name:expr.text,namespace:ts.isNamespaceImport(d)};
    }
    if(ts.isVariableDeclaration(d) && ts.isIdentifier(d.name) &&
       d.parent.flags & ts.NodeFlags.Const && d.end<expr.pos) return binding(d.initializer,depth+1);
  }
  const calls=[];
  function visit(n){
    if(ts.isCallExpression(n)){
      const ref=binding(n.expression);
      if(ref && !ref.namespace){
        calls.push([n.getStart(file),n.end,ref.name]);
      }
    }
    ts.forEachChild(n,visit);
  }
  visit(file);
  // A chain may contain several calls starting at the same offset.
  // Convert both UTF-16 bounds in one pass over the source.
  const offsets=new Map();
  let start=0, offset=0;
  for(const pos of calls.flatMap(([a,b])=>[a,b]).sort((a,b)=>a-b)){
    offset+=Buffer.byteLength(source.slice(start,pos));
    start=pos;
    offsets.set(pos,offset);
  }
  result.push(calls.map(([a,b,ref])=>[offsets.get(a),offsets.get(b),ref]));
}
process.stdout.write(JSON.stringify(result));
