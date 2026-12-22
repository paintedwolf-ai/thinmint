package resolve

import "testing"

func TestJavaNames(t *testing.T) {
	t.Parallel()
	p := project(t, rows{
		"org.junit.jupiter.api.Assertions": {"assertEquals"},
	}, map[string]string{
		"src/main/java/shop/Cart.java": `package shop;

public class Cart extends Base {
    private int total;
    static final int LIMIT = 3;
    public Cart(int total) { this.total = total; }
    public int total() { return total; }
    public int add(int a) { return a; }
    public int add(int a, int b) { return a + b; }
    static class Line { int price() { return 1; } }
    Line line() { return new Line(); }
}
`,
		"src/main/java/shop/Base.java": "package shop;\n\nclass Base {\n    void shared() {}\n}\n",
		"src/main/java/tax/Rates.java": "package tax;\n\npublic class Rates {\n    public static int rate() { return 1; }\n}\n",
		"src/main/java/shop/Open.java": "package shop;\n\npublic class Open extends org.lib.Thing {\n    void own() {}\n}\n",
		"src/test/java/shop/CartTest.java": `package shop;

import static org.junit.jupiter.api.Assertions.*;
import static tax.Rates.rate;
import org.junit.jupiter.api.Test;
import tax.Rates;
import org.other.Tool;

class CartTest {
    private Cart cart = new Cart(1);

    @Test
    void adds(Object given) {
        assertEquals(1, cart.total()); //1
        cart.add(1); //2
        cart.add(1, 2); //3
        cart.shared(); //4
        cart.line().price(); //5
        rate(); //6
        Rates.rate(); //7
        Tool.run(); //8
        helper(); //9
        missing(); //10
        given.foo(); //11
        int limit = Cart.LIMIT; //12
        String text = "a"; //13
        text.trim(); //14
        int rate = 1;
        use(rate); //15
        var made = new Open();
        made.own(); //16
        made.other(); //17
        this.cart.total(); //18
        java.util.List.of(); //19
        log.info(); //23
        tax.Rates.rate(); //24
        Runnable r = () -> cart.total(); //20
        String cart = "b";
        cart.total(); //21
    }

    void helper() {}
}

class Hidden {
    static class String {}
    String own; //22
}
`,
	})
	expect(t, p, "src/test/java/shop/CartTest.java", []want{
		{"//1", "assertEquals", "external org.junit.jupiter.api.Assertions.assertEquals"},
		{"//1", "cart.total", "Cart.java:7 function"},
		{"//2", "cart.add", "Cart.java:8 function"},
		{"//3", "cart.add", "Cart.java:9 function"},
		{"//4", "cart.shared", "Base.java:4 function"},
		{"//5", "cart.line().price", "Cart.java:10 function"},
		{"//6", "rate", "Rates.java:4 function"},
		{"//7", "Rates.rate", "Rates.java:4 function"},
		{"//8", "Tool.run", "external org.other.Tool.run"},
		{"//9", "helper", "CartTest.java:42 function"},
		{"//10", "missing", "unknown"},
		{"//11", "given.foo", "external java.lang.Object.foo"},
		{"//12", "Cart.LIMIT", "Cart.java:5 field"},
		{"//13", "String", "external java.lang.String"},
		{"//14", "text.trim", "external java.lang.String.trim"},
		{"//15", "rate", "CartTest.java:28 name"},
		{"//16", "made.own", "Open.java:4 function"},
		{"//17", "made.other", "unknown"},
		{"//18", "this.cart.total", "Cart.java:7 function"},
		{"//19", "java.util.List.of", "external java.util.List.of assumed"},
		{"//23", "log.info", "unknown"},
		{"//24", "tax.Rates.rate", "Rates.java:4 function"},
		{"//20", "cart.total", "Cart.java:7 function"},
		{"//21", "cart.total", "external java.lang.String.total"},
		{"//22", "String", "CartTest.java:46 class"},
	})
	id := p.Identity(at(t, p, "src/test/java/shop/CartTest.java", "//7", "Rates.rate"))
	if names, ok := id.In("tax.Rates"); !ok || len(names) != 1 || id.FullName() != "tax.Rates.rate" {
		t.Errorf("full name: %q in tax.Rates: %q", id.FullName(), names)
	}
}

func TestKotlinNames(t *testing.T) {
	t.Parallel()
	p := project(t, rows{
		"io.kotest.matchers": {"shouldBe"},
	}, map[string]string{
		"src/main/kotlin/shop/Cart.kt": `package shop

class Cart(val total: Int) : Base() {
    fun add(a: Int): Cart = this
    companion object {
        fun empty(): Cart = Cart(0)
    }
}

open class Base {
    fun shared() {}
}

fun Cart.double(): Int = 2

fun top(): Cart = Cart(1)

fun String.slug(): Int = 1

fun <T> T.present(): Int = 1

object Registry {
    fun find() {}
}
`,
		"src/test/kotlin/other/CartTest.kt": `package other

import shop.Cart
import shop.double
import shop.top as make
import shop.Registry
import shop.slug
import shop.present
import io.kotest.matchers.*
import org.lib.verify

class CartTest {
    private val cart = Cart(1)

    fun adds(given: Any) {
        cart.add(1) //1
        cart.shared() //2
        cart.double() //3
        make().add(2) //4
        Cart.empty() //5
        Registry.find() //6
        verify(1) //7
        helper() //8
        missing() //9
        println("x") //10
        val cart: String = "a"
        cart.length //11
        cart.add(1) //12
        val size = make().total
        size.toString() //13
        listOf(1).forEach { cart.length } //14
        cart.slug() //15
        size.slug() //16
        given.present() //17
        size shouldBe 1 //18
    }

    private fun helper() {}
}
`,
	})
	expect(t, p, "src/test/kotlin/other/CartTest.kt", []want{
		{"//1", "cart.add", "Cart.kt:4 function"},
		{"//2", "cart.shared", "Cart.kt:11 function"},
		{"//3", "cart.double", "Cart.kt:14 function"},
		{"//4", "make().add", "Cart.kt:4 function"},
		{"//5", "Cart.empty", "Cart.kt:6 function"},
		{"//6", "Registry.find", "Cart.kt:23 function"},
		{"//7", "verify", "external org.lib.verify"},
		{"//8", "helper", "CartTest.kt:38 function"},
		{"//9", "missing", "unknown"},
		{"//10", "println", "external kotlin.io.println assumed"},
		{"//11", "cart.length", "external kotlin.String.length assumed"},
		{"//12", "cart.add", "external kotlin.String.add assumed"},
		{"//13", "size.toString", "external kotlin.Int.toString"},
		{"//14", "cart.length", "external kotlin.String.length assumed"},
		{"//15", "cart.slug", "Cart.kt:18 function assumed"},
		{"//16", "size.slug", "external kotlin.Int.slug"},
		{"//17", "given.present", "Cart.kt:20 function assumed"},
	})
}
